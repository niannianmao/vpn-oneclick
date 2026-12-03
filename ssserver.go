// ssserver.go
// 自研轻量级 Shadowsocks AEAD (AES-128-GCM) TCP 服务端。
// 仅使用 Go 标准库，不依赖任何第三方开源项目。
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
	tagSize   = 16
	saltSize  = 16 // AES-128 密钥长度
	keySize   = 16
	chunkSize = 8192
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

// nonce 按小端方式自增。
func incNonce(n []byte) {
	for i := 0; i < len(n); i++ {
		n[i]++
		if n[i] != 0 {
			return
		}
	}
}

// readChunk 读取并解密一个 AEAD 数据块。
// 前 2 字节是加密后的长度，其后是密文与 16 字节 tag。
// 利用 GCM 的 CTR keystream 先解出明文长度，再读取完整块并校验 tag。
func readChunk(r io.Reader, aead cipher.AEAD, nonce []byte, aad []byte) ([]byte, error) {
	var encLen [2]byte
	if _, err := io.ReadFull(r, encLen[:]); err != nil {
		return nil, err
	}

	// 用全 0 明文加密得到前 2 字节 keystream（AAD 不影响 keystream）。
	zero := make([]byte, 2)
	ksFull := aead.Seal(nil, nonce, zero, nil)
	plainLen := int(binary.BigEndian.Uint16([]byte{
		encLen[0] ^ ksFull[0],
		encLen[1] ^ ksFull[1],
	}))

	rest := make([]byte, plainLen+tagSize)
	if _, err := io.ReadFull(r, rest); err != nil {
		return nil, err
	}

	ciphertext := make([]byte, 0, 2+plainLen+tagSize)
	ciphertext = append(ciphertext, encLen[:]...)
	ciphertext = append(ciphertext, rest...)

	plain, err := aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, err
	}
	incNonce(nonce)
	return plain[2:], nil
}

// writeChunk 加密并写入一个 AEAD 数据块。
func writeChunk(w io.Writer, aead cipher.AEAD, nonce []byte, data []byte, aad []byte) error {
	if len(data) > 65535 {
		return errors.New("chunk too large")
	}
	plain := make([]byte, 2+len(data))
	binary.BigEndian.PutUint16(plain[:2], uint16(len(data)))
	copy(plain[2:], data)
	ciphertext := aead.Seal(nil, nonce, plain, aad)
	if _, err := w.Write(ciphertext); err != nil {
		return err
	}
	incNonce(nonce)
	return nil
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

	salt := make([]byte, saltSize)
	if _, err := io.ReadFull(conn, salt); err != nil {
		return
	}

	block, err := aes.NewCipher(subKey(salt, key))
	if err != nil {
		return
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return
	}

	readNonce := make([]byte, 12)
	writeNonce := make([]byte, 12)

	// 首个数据块的 AAD 为 salt。
	first, err := readChunk(conn, aead, readNonce, salt)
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

	// 远端 -> 客户端：明文加密为 SS 数据块。
	go func() {
		defer wg.Done()
		defer conn.Close()
		defer remote.Close()
		buf := make([]byte, chunkSize)
		for {
			n, err := remote.Read(buf)
			if n > 0 {
				if e := writeChunk(conn, aead, writeNonce, buf[:n], nil); e != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	// 客户端 -> 远端：解密 SS 数据块后转发。
	go func() {
		defer wg.Done()
		defer conn.Close()
		defer remote.Close()
		for {
			data, err := readChunk(conn, aead, readNonce, nil)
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

	// 防止随机盐生成失败静默通过。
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
