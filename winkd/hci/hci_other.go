//go:build !linux

package hci

import "errors"

type Report struct {
	EventType, AddrType byte
	Addr                uint64
	Data                []byte
	RSSI                int8
}

type Scanner struct{}

func Open(int) (*Scanner, error)        { return nil, errors.New("hci: linux only") }
func (*Scanner) Run(func(Report)) error { return errors.New("hci: linux only") }
func (*Scanner) SetActive(bool) error   { return errors.New("hci: linux only") }
func (*Scanner) Active() bool           { return false }
func (*Scanner) Addr() (string, error)  { return "", errors.New("hci: linux only") }
func (*Scanner) Close() error           { return nil }
