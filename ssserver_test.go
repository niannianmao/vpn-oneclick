package main

import (
	"bytes"
	"crypto/cipher"
	"testing"
)

func newTestAEAD(t *testing.T, salt []byte) cipher.AEAD {
	t.Helper()
	aead, err := makeAEAD(salt, masterKey("test-password"))
	if err != nil {
		t.Fatal(err)
	}
	return aead
}

func TestRecordRoundTrip(t *testing.T) {
	salt := make([]byte, saltSize)
	for i := range salt {
		salt[i] = byte(i + 1)
	}
	aead := newTestAEAD(t, salt)
	payload := []byte("hello shadowsocks aead")

	var buf bytes.Buffer
	nonce := make([]byte, 12)
	if err := writeRecord(&buf, aead, nonce, payload); err != nil {
		t.Fatal(err)
	}
	// 长度与载荷分别加密：2+16 + len+16
	wantLen := 2 + tagSize + len(payload) + tagSize
	if buf.Len() != wantLen {
		t.Fatalf("wire size = %d, want %d", buf.Len(), wantLen)
	}
	readNonce := make([]byte, 12)
	got, err := readRecord(&buf, aead, readNonce)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload mismatch: got %q", got)
	}
}

func TestMultipleRecordsNonceIncrement(t *testing.T) {
	salt := []byte("abcdefghijklmnop")
	aead := newTestAEAD(t, salt)
	wn := make([]byte, 12)

	var buf bytes.Buffer
	msgs := [][]byte{[]byte("first"), []byte("second"), []byte("third")}
	for _, m := range msgs {
		if err := writeRecord(&buf, aead, wn, m); err != nil {
			t.Fatal(err)
		}
	}
	rn := make([]byte, 12)
	for i, want := range msgs {
		got, err := readRecord(&buf, aead, rn)
		if err != nil {
			t.Fatalf("record %d: %v", i, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("record %d mismatch: got %q", i, got)
		}
	}
}

func TestDirectionSeparation(t *testing.T) {
	// 收发方向各自 salt、各自 nonce，模拟真实客户端。
	c2sSalt := []byte("1111111111111111")
	s2cSalt := []byte("2222222222222222")
	c2sAEAD := newTestAEAD(t, c2sSalt)
	s2cAEAD := newTestAEAD(t, s2cSalt)

	var req bytes.Buffer
	c2sNonce := make([]byte, 12)
	reqPayload := []byte("request")
	if err := writeRecord(&req, c2sAEAD, c2sNonce, reqPayload); err != nil {
		t.Fatal(err)
	}
	s2cNonce := make([]byte, 12)
	gotReq, err := readRecord(&req, c2sAEAD, s2cNonce)
	if err != nil || !bytes.Equal(gotReq, reqPayload) {
		t.Fatalf("c2s: got %q err %v", gotReq, err)
	}

	var resp bytes.Buffer
	s2cWriteNonce := make([]byte, 12)
	respPayload := []byte("response")
	if err := writeRecord(&resp, s2cAEAD, s2cWriteNonce, respPayload); err != nil {
		t.Fatal(err)
	}
	c2sReadNonce := make([]byte, 12)
	gotResp, err := readRecord(&resp, s2cAEAD, c2sReadNonce)
	if err != nil || !bytes.Equal(gotResp, respPayload) {
		t.Fatalf("s2c: got %q err %v", gotResp, err)
	}
}

func TestParseTarget(t *testing.T) {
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

	d := []byte{3, 7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 0x01, 0xbb}
	addr, _, err = parseTarget(d)
	if err != nil {
		t.Fatal(err)
	}
	if addr != "example:443" {
		t.Fatalf("domain addr = %s", addr)
	}
}
