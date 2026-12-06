package espapi

import "testing"

func TestRoundTrip(t *testing.T) {
	var m pbuf
	m = m.varint(1, 33).sint(2, -60).bytes(4, []byte{1, 2, 3}).varint(9, 0).float(5, 0.5)
	d, err := decode(m)
	if err != nil || d.v[1] != 33 || d.v[2] != 119 || string(d.b[4]) != "\x01\x02\x03" || d.float(5) != 0.5 { // zigzag(-60) = 119
		t.Fatalf("decode = %+v err %v", d, err)
	}
}
