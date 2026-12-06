package espapi

import "testing"

func TestRoundTrip(t *testing.T) {
	var m pbuf
	m = m.varint(1, 33).sint(2, -60).bytes(4, []byte{1, 2, 3}).varint(9, 0)
	f, err := fields(m)
	if err != nil || f[1] != 33 || f[2] != 119 { // zigzag(-60) = 119
		t.Fatalf("fields = %v err %v", f, err)
	}
}
