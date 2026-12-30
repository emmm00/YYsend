//go:build windows

package discovery

import (
	"net"
	"syscall"

	"golang.org/x/sys/windows"
)

// broadcastControl enables SO_BROADCAST so we can send to 255.255.255.255 as a
// multicast fallback (some phone hotspots forward broadcasts but drop multicast).
func broadcastControl(network, address string, c syscall.RawConn) error {
	var opErr error
	err := c.Control(func(fd uintptr) {
		opErr = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, windows.SO_BROADCAST, 1)
	})
	if err != nil {
		return err
	}
	return opErr
}

// ifaceBroadcastAddrs returns the directed broadcast address of every up,
// non-loopback IPv4 interface (e.g. 192.168.43.255 for 192.168.43.7/24).
// Sending to those is the most reliable way to reach peers on a phone hotspot,
// where the OS may route subnet broadcasts out of the wrong interface.
func ifaceBroadcastAddrs() []string {
	var out []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipn.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			mask := ipn.Mask
			if len(mask) != 4 {
				continue
			}
			b := make(net.IP, 4)
			for i := 0; i < 4; i++ {
				b[i] = ip4[i] | ^mask[i]
			}
			out = append(out, b.String())
		}
	}
	return out
}
