//go:build linux

package hci

import "testing"

func TestParseReports(t *testing.T) {
	// 1 report: ADV_IND, random, addr 11:22:33:44:55:66 (LE on air), 3 data bytes, rssi -70
	p := []byte{1, 0, 1, 0x66, 0x55, 0x44, 0x33, 0x22, 0x11, 3, 0x02, 0x01, 0x06, 0xBA}
	var got []Report
	parseReports(p, func(r Report) { got = append(got, r) })
	if len(got) != 1 || got[0].Addr != 0x112233445566 || got[0].RSSI != -70 || got[0].AddrType != 1 || len(got[0].Data) != 3 {
		t.Fatalf("got %+v", got)
	}
}
