package api

import (
	"net"

	"golang.org/x/sys/unix"
)

// Limit unsent data, not the TCP window: bytes already in flight can still
// fill a long-distance link. Restore the original setting for keep-alive.
func limitWriteAhead(conn net.Conn, mbps int) func() {
	tcp, ok := conn.(*net.TCPConn)
	if !ok {
		return nil
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		return nil
	}
	var restore func()
	_ = raw.Control(func(fd uintptr) {
		prev, err := unix.GetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT)
		limit := max(4096, mbps*1250)
		if err != nil || prev > 0 && prev <= limit {
			return
		}
		if unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT, limit) == nil {
			restore = func() {
				_ = raw.Control(func(fd uintptr) {
					_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT, prev)
				})
			}
		}
	})
	return restore
}
