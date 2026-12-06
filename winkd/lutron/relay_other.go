//go:build !linux

package lutron

import "errors"

type Relay struct {
	UART, Link, Events, Trace string
	Log                       func(string, ...any)
}

func (r *Relay) Run() error { return errors.New("lutron relay: linux only") }

type ReportMsg struct {
	Serial    uint32 `json:"serial"`
	Component uint16 `json:"component"`
	Action    byte   `json:"action"`
	Data      string `json:"data"`
}

func ListenReports(string, func(ReportMsg)) error { return errors.New("linux only") }
