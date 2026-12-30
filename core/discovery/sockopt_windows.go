//go:build windows

package discovery

import (
	"net"
	"syscall"

	"fishsend/core/proto"

	"golang.org/x/net/ipv4"
	"golang.org/x/sys/windows"
)

func reuseControl(network, address string, c syscall.RawConn) error {
	var opErr error
	err := c.Control(func(fd uintptr) {
		opErr = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, windows.SO_REUSEADDR, 1)
	})
	if err != nil {
		return err
	}
	return opErr
}

func joinAll(conn net.PacketConn) {
	pc := ipv4.NewPacketConn(conn)
	// NOTE: port is required — x/net/ipv4 panics on a nil IP when port is 0.
	gaddr, err := net.ResolveUDPAddr("udp4", proto.McastAddr)
	if err != nil || gaddr == nil {
		return
	}
	ifaces, _ := net.Interfaces()
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagMulticast == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		ifc := ifc
		_ = pc.JoinGroup(&ifc, gaddr)
	}
}
