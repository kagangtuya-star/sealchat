//go:build !linux

package api

import "net"

func limitWriteAhead(net.Conn, int) func() { return nil }
