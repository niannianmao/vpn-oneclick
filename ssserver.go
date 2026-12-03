// ssserver.go
// 自研轻量级 Shadowsocks AEAD (AES-128-GCM) TCP 服务端。
// 仅使用 Go 标准库，不依赖任何第三方开源项目。
// 协议与 go-shadowsocks2 / Clash 等标准客户端完全兼容：
//   - 长度字段与载荷分别独立 AEAD 加密，各带 16 字节 tag
//   - 全程 AAD 为 nil，salt 仅用于 HKDF 派生子密钥
//   - 收发两个方向各自发送 salt、各自派生密钥、各自维护 nonce
//
// 编译: CGO_ENABLED=0 GO111MODULE=off go build -ldflags="-s -w" -o ssserver ssserver.go
// 运行: ./ssserver -port 8388 -password YOUR_PASSWORD

package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"sync"
	"time"
)

const (
	tagSize         = 16
	saltSize        = 16 // AES-128 密钥长度
	keySize         = 16
	payloadSizeMask = 0x3FFF // 16383, 单个 record 明文长度上限
	chunkSize       = payloadSizeMask
)

// masterKey 由密码派生：MD5(password)，取前 16 字节作为 AES-128 密钥。
func masterKey(password string) []byte {
	sum := md5.Sum([]byte(password))
	return sum[:]
}

// hkdfExtract 与 hkdfExpand 实现 RFC 5869 的 HKDF-SHA1，
// Shadowsocks AEAD 用它从 salt + masterKey 派生 ss-subkey。
func hkdfExtract(salt, ikm []byte) []byte {
	mac := hmac.New(sha1.New, salt)
	mac.Write(ikm)
	return mac.Sum(nil)
}

func hkdfExpand(prk, info []byte, l int) []byte {
	out := make([]byte, 0, l)
	var t []byte
	for i := byte(1); len(out) < l; i++ {
		mac := hmac.New(sha1.New, prk)
		mac.Write(t)
		mac.Write(info)
		mac.Write([]byte{i})
		t = mac.Sum(nil)
		out = append(out, t...)
	}
	return out[:l]
}

func subKey(salt, key []byte) []byte {
	return hkdfExpand(hkdfExtract(salt, key), []byte("ss-subkey"), keySize)
}

// makeAEAD 用 salt 派生子密钥并构造 AES-128-GCM。
func makeAEAD(salt, key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(subKey(salt, key))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// nonce 按小端方式自增。
func incNonce(n []byte) {
	for i := 0; i < len(n); i++ {
		n[i]++
		if n[i] != 0 {
			return
		}
	}
}

// writeRecord 写入一个标准 SS AEAD record：
//   [Seal(2字节长度)] [Seal(载荷)]
// 长度和载荷各自独立加密，AAD 均为 nil，nonce 各递增一次。
func writeRecord(w io.Writer, aead cipher.AEAD, nonce []byte, data []byte) error {
	if len(data) == 0 || len(data) > payloadSizeMask {
		return errors.New("invalid record payload size")
	}
	var lengthBuf [2]byte
	binary.BigEndian.PutUint16(lengthBuf[:], uint16(len(data)))

	encLen := aead.Seal(nil, nonce, lengthBuf[:], nil)
	incNonce(nonce)
	encPayload := aead.Seal(nil, nonce, data, nil)
	incNonce(nonce)

	if _, err := w.Write(encLen); err != nil {
		return err
	}
	_, err := w.Write(encPayload)
	return err
}

// readRecord 读取并解密一个标准 SS AEAD record，返回明文载荷。
func readRecord(r io.Reader, aead cipher.AEAD, nonce []byte) ([]byte, error) {
	encLen := make([]byte, 2+tagSize)
	if _, err := io.ReadFull(r, encLen); err != nil {
		return nil, err
	}
	plainLen, err := aead.Open(nil, nonce, encLen, nil)
	if err != nil {
		return nil, err
	}
	incNonce(nonce)
	size := int(binary.BigEndian.Uint16(plainLen[:2])) & payloadSizeMask
	if size == 0 {
		return []byte{}, nil
	}

	encPayload := make([]byte, size+tagSize)
	if _, err := io.ReadFull(r, encPayload); err != nil {
		return nil, err
	}
	payload, err := aead.Open(nil, nonce, encPayload, nil)
	if err != nil {
		return nil, err
	}
	incNonce(nonce)
	return payload, nil
}

// parseTarget 解析 SS 请求头: atyp + addr + port + payload。
func parseTarget(b []byte) (string, []byte, error) {
	if len(b) < 1 {
		return "", nil, errors.New("empty target")
	}
	var host string
	pos := 1
	switch b[0] {
	case 1: // IPv4
		if len(b) < 7 {
			return "", nil, errors.New("short IPv4 target")
		}
		host = net.IP(b[1:5]).String()
		pos = 5
	case 3: // domain name
		if len(b) < 2 {
			return "", nil, errors.New("short domain target")
		}
		l := int(b[1])
		if len(b) < 2+l+2 {
			return "", nil, errors.New("short domain target")
		}
		host = string(b[2 : 2+l])
		pos = 2 + l
	case 4: // IPv6
		if len(b) < 19 {
			return "", nil, errors.New("short IPv6 target")
		}
		host = net.IP(b[1:17]).String()
		pos = 17
	default:
		return "", nil, errors.New("unsupported address type")
	}
	port := binary.BigEndian.Uint16(b[pos : pos+2])
	pos += 2
	addr := net.JoinHostPort(host, strconv.Itoa(int(port)))
	return addr, b[pos:], nil
}

func handleConn(conn net.Conn, key []byte) {
	defer conn.Close()

	// 读方向：读取客户端 salt，派生解密密钥。
	clientSalt := make([]byte, saltSize)
	if _, err := io.ReadFull(conn, clientSalt); err != nil {
		return
	}
	readAEAD, err := makeAEAD(clientSalt, key)
	if err != nil {
		return
	}
	readNonce := make([]byte, 12)

	// 写方向：生成并发送服务端 salt，派生加密密钥。
	serverSalt := make([]byte, saltSize)
	if _, err := rand.Read(serverSalt); err != nil {
		return
	}
	writeAEAD, err := makeAEAD(serverSalt, key)
	if err != nil {
		return
	}
	if _, err := conn.Write(serverSalt); err != nil {
		return
	}
	writeNonce := make([]byte, 12)

	// 第一个 record 的载荷是目标地址 + 初始数据。
	first, err := readRecord(conn, readAEAD, readNonce)
	if err != nil {
		return
	}
	target, payload, err := parseTarget(first)
	if err != nil {
		return
	}

	remote, err := net.DialTimeout("tcp", target, 10*time.Second)
	if err != nil {
		return
	}
	defer remote.Close()

	if len(payload) > 0 {
		if _, err := remote.Write(payload); err != nil {
			return
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)

	// 远端 -> 客户端：明文按 record 加密后写出。
	go func() {
		defer wg.Done()
		defer conn.Close()
		defer remote.Close()
		buf := make([]byte, chunkSize)
		for {
			n, err := remote.Read(buf)
			if n > 0 {
				if e := writeRecord(conn, writeAEAD, writeNonce, buf[:n]); e != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	// 客户端 -> 远端：解密 record 后转发。
	go func() {
		defer wg.Done()
		defer conn.Close()
		defer remote.Close()
		for {
			data, err := readRecord(conn, readAEAD, readNonce)
			if err != nil {
				return
			}
			if len(data) == 0 {
				continue
			}
			if _, err := remote.Write(data); err != nil {
				return
			}
		}
	}()

	wg.Wait()
}

func main() {
	port := flag.Int("port", 0, "listening port")
	password := flag.String("password", "", "shared password")
	flag.Parse()

	if *port <= 0 || *port > 65535 || *password == "" {
		log.Fatal("usage: ssserver -port <port> -password <password>")
	}

	key := masterKey(*password)

	probe := make([]byte, saltSize)
	if _, err := rand.Read(probe); err != nil {
		log.Fatalf("crypto/rand unavailable: %v", err)
	}

	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", *port))
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	log.Printf("ssserver listening on :%d (aes-128-gcm)", *port)
	for {
		c, err := ln.Accept()
		if err != nil {
			log.Printf("accept: %v", err)
			continue
		}
		go handleConn(c, key)
	}
}
