package lutron

import (
	"reflect"
	"testing"
)

func TestPicoEvents(t *testing.T) {
	p := Pico{Serial: 1234, Model: "PJ-3BRL", Buttons: []Button{
		{Component: 2, Type: 5, PresetIDs: []int64{10}, Event: buttonName("PJ-3BRL", 2, 5)},
		{Component: 3, Type: 5, PresetIDs: []int64{11}, Event: buttonName("PJ-3BRL", 3, 5)},
		{Component: 4, Type: 5, PresetIDs: []int64{12}, Event: buttonName("PJ-3BRL", 4, 5)},
		{Component: 5, Type: 6, PresetIDs: []int64{13}, Event: buttonName("PJ-3BRL", 5, 6)},
		{Component: 6, Type: 7, PresetIDs: []int64{14}, Event: buttonName("PJ-3BRL", 6, 7)},
	}}
	want := []string{"on", "favorite", "off", "raise", "raise_release", "lower", "lower_release"}
	if got := p.EventTypes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("event types %v", got)
	}
	cases := []struct {
		cmd  string
		args map[string]any
		want string
	}{
		{"PresetActivate", map[string]any{"PresetID": 12.0}, "off"},
		{"Raise", map[string]any{"PresetID": 13.0}, "raise"},
		{"RaiseLowerStop", map[string]any{"ObjectId": 14.0}, "lower_release"},
	}
	for _, c := range cases {
		s, ev, ok := Resolve([]Pico{p}, c.cmd, c.args)
		if !ok || s != 1234 || ev != c.want {
			t.Errorf("%s %v -> %d %q %v", c.cmd, c.args, s, ev, ok)
		}
	}
	if _, _, ok := Resolve([]Pico{p}, "PresetActivate", map[string]any{"PresetID": 99.0}); ok {
		t.Error("unknown preset resolved")
	}
}
