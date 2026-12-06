package espapi

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"

	"github.com/flynn/noise"
)

// clientHandshake plays aioesphomeapi's side of the Noise handshake.
func clientHandshake(t *testing.T, c net.Conn, psk []byte) (enc, dec *noise.CipherState, hello []byte, err error) {
	hs, _ := noise.NewHandshakeState(noise.Config{CipherSuite: noiseSuite, Pattern: noise.HandshakeNN,
		Initiator: true, Prologue: []byte("NoiseAPIInit\x00\x00"), PresharedKey: psk, PresharedKeyPlacement: 0})
	msg, _, _, _ := hs.WriteMessage(nil, nil)
	frame := append([]byte{1, 0, 0}, 1, byte((len(msg)+1)>>8), byte(len(msg)+1), 0)
	c.Write(append(frame, msg...))
	r := bufio.NewReader(c)
	hello, err = readNoiseFrame(r)
	if err != nil {
		return
	}
	p, err := readNoiseFrame(r)
	if err != nil {
		return
	}
	if p[0] != 0 {
		return nil, nil, hello, io.ErrUnexpectedEOF
	}
	_, enc, dec, err = hs.ReadMessage(nil, p[1:])
	return
}

func TestNoiseRoundTrip(t *testing.T) {
	psk := bytes.Repeat([]byte{7}, 32)
	a, b := net.Pipe()
	defer a.Close()
	srvc := make(chan *noiseFramer, 1)
	go func() {
		f, err := noiseHandshake(b, bufio.NewReader(b), psk, "wink-hub", "0221cc000000")
		if err != nil {
			t.Error(err)
		}
		srvc <- f
	}()
	enc, dec, hello, err := clientHandshake(t, a, psk)
	if err != nil {
		t.Fatal(err)
	}
	if string(hello) != "\x01wink-hub\x000221cc000000\x00" {
		t.Fatalf("server hello %q", hello)
	}
	srv := <-srvc
	// client -> server: PingRequest (7), empty
	ct, _ := enc.Encrypt(nil, nil, []byte{0, 7, 0, 0})
	go a.Write(append([]byte{1, 0, byte(len(ct))}, ct...))
	typ, p, err := srv.read()
	if err != nil || typ != 7 || len(p) != 0 {
		t.Fatalf("server read %d %x %v", typ, p, err)
	}
	// server -> client
	go srv.write(8, []byte{1, 2})
	f, err := readNoiseFrame(bufio.NewReader(a))
	if err != nil {
		t.Fatal(err)
	}
	pt, err := dec.Decrypt(nil, nil, f)
	if err != nil || binary.BigEndian.Uint16(pt) != 8 || !bytes.Equal(pt[4:], []byte{1, 2}) {
		t.Fatalf("client got %x %v", pt, err)
	}
}

func TestNoiseWrongKey(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	go func() {
		_, err := noiseHandshake(b, bufio.NewReader(b), bytes.Repeat([]byte{7}, 32), "n", "m")
		if err == nil {
			t.Error("handshake with wrong key succeeded")
		}
		b.Close()
	}()
	r := bufio.NewReader(a)
	hs, _ := noise.NewHandshakeState(noise.Config{CipherSuite: noiseSuite, Pattern: noise.HandshakeNN,
		Initiator: true, Prologue: []byte("NoiseAPIInit\x00\x00"), PresharedKey: bytes.Repeat([]byte{8}, 32)})
	msg, _, _, _ := hs.WriteMessage(nil, nil)
	go a.Write(append([]byte{1, 0, 0, 1, 0, byte(len(msg) + 1), 0}, msg...))
	readNoiseFrame(r) // hello
	p, err := readNoiseFrame(r)
	if err != nil || string(p) != "\x01Handshake MAC failure" {
		t.Fatalf("got %q %v", p, err)
	}
}

func TestPlaintextClientRejected(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	go func() {
		noiseHandshake(b, bufio.NewReader(b), make([]byte, 32), "n", "m")
		b.Close()
	}()
	go a.Write([]byte{0, 0, 1}) // plaintext HelloRequest framing
	p, err := readNoiseFrame(bufio.NewReader(a))
	if err != nil || p[0] != 1 {
		t.Fatalf("got %q %v", p, err)
	}
}
