package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"testing"
)

func newTestAEAD(t *testing.T, salt []byte) (cipher.AEAD, []byte) {
	t.Helper()
	block, err := aes.NewCipher(subKey(salt, masterKey("test-password")))
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	return aead, make([]byte, 12)
}

func TestChunkRoundTripWithoutAAD(t *testing.T) {
	salt := make([]byte, saltSize)
	for i := range salt {
		salt[i] = byte(i + 1)
	}
	aead, nonce := newTestAEAD(t, salt)
	payload := []byte("hello shadowsocks aead")

	var buf bytes.Buffer
	writeNonce := make([]byte, 12)
	if err := writeChunk(&buf, aead, writeNonce, payload, nil); err != nil {
		t.Fatal(err)
	}
	got, err := readChunk(&buf, aead, nonce, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload mismatch: got %q", got)
	}
}

func TestFirstChunkWithSaltAsAAD(t *testing.T) {
	salt := []byte("0123456789abcdef")
	aead, readNonce := newTestAEAD(t, salt)
	payload := []byte("\x01\x7f\x00\x00\x01\x00\x50hello")

	var buf bytes.Buffer
	writeNonce := make([]byte, 12)
	if err := writeChunk(&buf, aead, writeNonce, payload, salt); err != nil {
		t.Fatal(err)
	}
	got, err := readChunk(&buf, aead, readNonce, salt)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload mismatch: got %q", got)
	}
	// 用错误 AAD 解密必须失败
	var buf2 bytes.Buffer
	writeNonce2 := make([]byte, 12)
	_ = writeChunk(&buf2, aead, writeNonce2, payload, salt)
	badNonce := make([]byte, 12)
	if _, err := readChunk(&buf2, aead, badNonce, []byte("wrong-aad-value")); err == nil {
		t.Fatal("expected AAD mismatch error")
	}
}

func TestMultipleChunksNonceIncrement(t *testing.T) {
	salt := []byte("abcdefghijklmnop")
	aead, readNonce := newTestAEAD(t, salt)
	writeNonce := make([]byte, 12)

	var buf bytes.Buffer
	msgs := [][]byte{[]byte("first"), []byte("second"), []byte("third")}
	for _, m := range msgs {
		if err := writeChunk(&buf, aead, writeNonce, m, nil); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range msgs {
		got, err := readChunk(&buf, aead, readNonce, nil)
		if err != nil {
			t.Fatalf("chunk %d: %v", i, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("chunk %d mismatch: got %q", i, got)
		}
	}
}

func TestParseTarget(t *testing.T) {
	// IPv4 + port 8080 + payload
	b := []byte{1, 127, 0, 0, 1, 0x1f, 0x90, 'p', 'a', 'y'}
	addr, payload, err := parseTarget(b)
	if err != nil {
		t.Fatal(err)
	}
	if addr != "127.0.0.1:8080" {
		t.Fatalf("addr = %s", addr)
	}
	if string(payload) != "pay" {
		t.Fatalf("payload = %q", payload)
	}

	// domain + port 443
	d := []byte{3, 7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 0x01, 0xbb}
	addr, _, err = parseTarget(d)
	if err != nil {
		t.Fatal(err)
	}
	if addr != "example:443" {
		t.Fatalf("domain addr = %s", addr)
	}
}
