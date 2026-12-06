package espapi

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/flynn/noise"
)

// framer reads and writes API messages over one connection, either in the
// plaintext framing (0x00, varint length, varint type) or Noise-encrypted
// (0x01, u16 length, then an encrypted u16 type, u16 length, payload).
type framer interface {
	read() (typ int, payload []byte, err error)
	write(typ int, payload []byte) error
}

const maxFrame = 1 << 16

type plainFramer struct {
	c   net.Conn
	r   *bufio.Reader
	wmu sync.Mutex
}

func (f *plainFramer) read() (int, []byte, error) {
	pre, err := f.r.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	if pre != 0 {
		return 0, nil, fmt.Errorf("unexpected frame indicator 0x%02x", pre)
	}
	n, err := binary.ReadUvarint(f.r)
	if err != nil || n > maxFrame {
		return 0, nil, errors.New("bad frame length")
	}
	typ, err := binary.ReadUvarint(f.r)
	if err != nil {
		return 0, nil, err
	}
	p := make([]byte, n)
	if _, err := io.ReadFull(f.r, p); err != nil {
		return 0, nil, err
	}
	return int(typ), p, nil
}

func (f *plainFramer) write(typ int, payload []byte) error {
	b := []byte{0}
	b = binary.AppendUvarint(b, uint64(len(payload)))
	b = binary.AppendUvarint(b, uint64(typ))
	b = append(b, payload...)
	f.wmu.Lock()
	defer f.wmu.Unlock()
	f.c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := f.c.Write(b)
	return err
}

// Noise_NNpsk0_25519_ChaChaPoly_SHA256 with ESPHome's prologue.
var noiseSuite = noise.NewCipherSuite(noise.DH25519, noise.CipherChaChaPoly, noise.HashSHA256)

type noiseFramer struct {
	c        net.Conn
	r        *bufio.Reader
	wmu      sync.Mutex
	enc, dec *noise.CipherState
}

func readNoiseFrame(r *bufio.Reader) ([]byte, error) {
	var h [3]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	if h[0] != 1 {
		return nil, fmt.Errorf("unexpected frame indicator 0x%02x", h[0])
	}
	p := make([]byte, int(h[1])<<8|int(h[2]))
	_, err := io.ReadFull(r, p)
	return p, err
}

func writeNoiseFrame(c net.Conn, p []byte) error {
	if len(p) >= maxFrame {
		return errors.New("frame too large")
	}
	c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := c.Write(append([]byte{1, byte(len(p) >> 8), byte(len(p))}, p...))
	return err
}

// noiseHandshake runs the responder side. A client that speaks plaintext gets
// the explicit reject ESPHome sends, which aioesphomeapi reports as
// "requires encryption".
func noiseHandshake(c net.Conn, r *bufio.Reader, psk []byte, name, mac string) (*noiseFramer, error) {
	pre, err := r.Peek(1)
	if err != nil {
		return nil, err
	}
	reject := func(why string) error {
		writeNoiseFrame(c, append([]byte{1}, why...))
		return errors.New("handshake: " + why)
	}
	if pre[0] != 1 {
		return nil, reject("Bad indicator byte")
	}
	if _, err := readNoiseFrame(r); err != nil { // ClientHello, no content we use
		return nil, err
	}
	msg, err := readNoiseFrame(r)
	if err != nil {
		return nil, err
	}
	hello := append([]byte{1}, name...)
	hello = append(hello, 0)
	hello = append(hello, mac...)
	hello = append(hello, 0)
	if err := writeNoiseFrame(c, hello); err != nil {
		return nil, err
	}
	if len(msg) == 0 || msg[0] != 0 {
		return nil, reject("Bad handshake packet")
	}
	hs, err := noise.NewHandshakeState(noise.Config{
		CipherSuite:           noiseSuite,
		Pattern:               noise.HandshakeNN,
		Initiator:             false,
		Prologue:              []byte("NoiseAPIInit\x00\x00"),
		PresharedKey:          psk,
		PresharedKeyPlacement: 0,
	})
	if err != nil {
		return nil, err
	}
	if _, _, _, err := hs.ReadMessage(nil, msg[1:]); err != nil {
		return nil, reject("Handshake MAC failure")
	}
	out, dec, enc, err := hs.WriteMessage(nil, nil)
	if err != nil {
		return nil, err
	}
	if err := writeNoiseFrame(c, append([]byte{0}, out...)); err != nil {
		return nil, err
	}
	// For the responder, WriteMessage returns (initiator->responder, responder->initiator).
	return &noiseFramer{c: c, r: r, enc: enc, dec: dec}, nil
}

func (f *noiseFramer) read() (int, []byte, error) {
	ct, err := readNoiseFrame(f.r)
	if err != nil {
		return 0, nil, err
	}
	p, err := f.dec.Decrypt(nil, nil, ct)
	if err != nil {
		return 0, nil, errors.New("decrypt failed")
	}
	if len(p) < 4 || int(binary.BigEndian.Uint16(p[2:])) != len(p)-4 {
		return 0, nil, errors.New("bad encrypted frame")
	}
	return int(binary.BigEndian.Uint16(p)), p[4:], nil
}

func (f *noiseFramer) write(typ int, payload []byte) error {
	p := make([]byte, 4, 4+len(payload))
	binary.BigEndian.PutUint16(p, uint16(typ))
	binary.BigEndian.PutUint16(p[2:], uint16(len(payload)))
	p = append(p, payload...)
	f.wmu.Lock()
	defer f.wmu.Unlock()
	ct, err := f.enc.Encrypt(nil, nil, p)
	if err != nil {
		return err
	}
	return writeNoiseFrame(f.c, ct)
}

// LoadOrCreateKey reads a base64 32-byte API key from path, creating one
// (mode 0600) if the file does not exist. The key is never logged.
func LoadOrCreateKey(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		k := make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(k)+"\n"), 0o600); err != nil {
			return nil, err
		}
		return k, nil
	}
	if err != nil {
		return nil, err
	}
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(k) != 32 {
		return nil, fmt.Errorf("%s: want a base64 32-byte key", path)
	}
	return k, nil
}
