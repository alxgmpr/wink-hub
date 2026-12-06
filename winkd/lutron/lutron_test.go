package lutron

import (
	"reflect"
	"testing"
)

func TestPicoEvents(t *testing.T) {
	p := Pico{Serial: 1234, Model: "PJ-3BRL", Buttons: []Button{
		{Component: 2, Type: 5}, {Component: 3, Type: 5}, {Component: 4, Type: 5},
		{Component: 5, Type: 6}, {Component: 6, Type: 7},
	}}
	nameButtons(p.Buttons)
	want := []string{"on", "favorite", "off", "raise", "raise_release", "lower", "lower_release"}
	if got := p.EventTypes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("event types %v", got)
	}
	cases := []struct {
		comp   int
		action byte
		want   string
		ok     bool
	}{
		{4, ActionPress, "off", true},
		{4, ActionRelease, "", false},
		{5, ActionPress, "raise", true},
		{6, ActionRelease, "lower_release", true},
		{9, ActionPress, "", false},
	}
	for _, c := range cases {
		ev, ok := Resolve([]Pico{p}, 1234, c.comp, c.action)
		if ok != c.ok || ev != c.want {
			t.Errorf("component %d action %d -> %q %v", c.comp, c.action, ev, ok)
		}
	}
	if _, ok := Resolve([]Pico{p}, 99, 4, ActionPress); ok {
		t.Error("unknown serial resolved")
	}
}

func TestFourButtonPico(t *testing.T) {
	bs := []Button{{Component: 8, Type: 5}, {Component: 9, Type: 6}, {Component: 10, Type: 7}, {Component: 11, Type: 5}}
	nameButtons(bs)
	p := Pico{Buttons: bs}
	want := []string{"on", "raise", "raise_release", "lower", "lower_release", "off"}
	if got := p.EventTypes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("event types %v", got)
	}
}
