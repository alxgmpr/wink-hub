//go:build !linux

package main

import (
	"errors"
	"os"
)

func openTTY(string, uint32, bool) (*os.File, error) {
	return nil, errors.New("serial ports: linux only")
}
