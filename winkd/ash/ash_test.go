package ash

import (
	"bytes"
	"testing"
)

// Known vector from UG101: RST frame is 1A C0 38 BC 7E (CANCEL, ctl, CRC, flag).
func TestEncodeRST(t *testing.T) {
	got := Encode([]byte{ctlRST})
	if want := []byte{0xC0, 0x38, 0xBC, 0x7E}; !bytes.Equal(got, want) {
		t.Fatalf("RST = % x, want % x", got, want)
	}
}

// UG101 example: version command payload 00 00 00 02 randomizes to 42 21 A8 56.
func TestRandomize(t *testing.T) {
	got := Randomize([]byte{0x00, 0x00, 0x00, 0x02})
	if want := []byte{0x42, 0x21, 0xA8, 0x56}; !bytes.Equal(got, want) {
		t.Fatalf("randomize = % x, want % x", got, want)
	}
	if !bytes.Equal(Randomize(got), []byte{0, 0, 0, 2}) {
		t.Fatal("randomize is not an involution")
	}
}

func TestStuffing(t *testing.T) {
	f := Encode([]byte{0x7E, 0x11, 0x00})
	for _, b := range f[:len(f)-1] {
		if b == flag || b == xon || b == xoff || b == cancel || b == sub {
			t.Fatalf("reserved byte %02x left unescaped in % x", b, f)
		}
	}
}
