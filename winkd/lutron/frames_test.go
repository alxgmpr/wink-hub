package lutron

import (
	"bytes"
	"testing"
)

func TestDeframe(t *testing.T) {
	// Captured host Ping and the coprocessor's reply (lutron/PROTOCOL.md).
	var d Deframer
	fs := d.Feed([]byte{0x7E, 0x02, 0x4B, 0xE2, 0x03, 0x26, 0x7E, 0x7E, 0x01, 0x3D, 0xE2, 0x04, 0x00, 0x79, 0x7E})
	if len(fs) != 2 || d.Bad != 0 {
		t.Fatalf("frames %v bad %d", fs, d.Bad)
	}
	if op, ok := fs[1].Opcode(); !ok || op != 0xE204 {
		t.Fatalf("opcode %04X %v", op, ok)
	}
	// RR frames are not I-frames.
	if fs := d.Feed([]byte{0x7E, 0x02, 0x8D, 0x80, 0x7E}); len(fs) != 1 || fs[0].IFrame() {
		t.Fatalf("RR %v", fs)
	}
	// Escaping round trip, split across feeds, and a corrupted frame.
	pl := []byte{0x05, 0x00, 0x82, 0x01, 0x02, 0x03, 0x04, 0x00, 0x09, 0x01, 0x02, 0x7E, 0x7D}
	w := Encode(0x01, 0x19, pl)
	got := append(d.Feed(w[:5]), d.Feed(w[5:])...)
	if len(got) != 1 || !bytes.Equal(got[0].Payload, pl) {
		t.Fatalf("round trip %v", got)
	}
	r, ok := ParseReport(got[0])
	if !ok || r.Serial != 0x01020304 || r.Seq != 0x82 || r.Component != 9 || r.Action != ActionRelease || !bytes.Equal(r.Data, []byte{0x7E, 0x7D}) {
		t.Fatalf("report %v %v", r, ok)
	}
	// A press captured from the hub: 4-button Pico, component 8 (on).
	fs = d.Feed([]byte{0x7E, 0x01, 0x4D, 0x05, 0x00, 0x81, 0x01, 0x02, 0x03, 0x04, 0x00, 0x08, 0x00, 0x00, crc8([]byte{0x01, 0x4D, 0x05, 0x00, 0x81, 0x01, 0x02, 0x03, 0x04, 0x00, 0x08, 0x00, 0x00}), 0x7E})
	if r, ok := ParseReport(fs[0]); !ok || r.Component != 8 || r.Action != ActionPress {
		t.Fatalf("press %v", r)
	}
	bad := Encode(0x01, 0x19, pl)
	bad[3] ^= 1
	if fs := d.Feed(bad); len(fs) != 0 || d.Bad != 1 {
		t.Fatalf("bad frame accepted: %v", fs)
	}
}
