package utils

import (
	"fmt"
	"io"
	"net"
)

// InstanceAddr is held while focus-helper runs; the OS frees it when the process dies.
const InstanceAddr = "127.0.0.1:50050"

// SingleInstance fails if another focus-helper already holds addr.
func SingleInstance(addr string) (io.Closer, error) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("focus-helper is already running (%s in use)", addr)
	}
	return l, nil
}
