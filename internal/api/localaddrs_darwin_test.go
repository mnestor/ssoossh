//go:build darwin

package api

import (
	"net"
	"net/netip"
	"testing"

	"golang.org/x/sys/unix"
)

// The ioctl's size and layout are hand-copied from the SDK; a mismatch
// shows as the kernel refusing the call (EINVAL, or ENXIO for an address it
// cannot find), never as a wrong answer. Asking about every global IPv6
// address this machine holds catches either. A machine with none passes
// trivially.
func TestIn6AddrFlags_ShouldAnswerForEveryGlobalIPv6Address(t *testing.T) {
	t.Parallel()

	fd, err := unix.Socket(unix.AF_INET6, unix.SOCK_DGRAM, 0)
	if err != nil {
		t.Skipf("no IPv6 socket on this machine: %v", err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })

	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatalf("net.Interfaces() = %v", err)
	}
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipNet.IP)
			if !ok || ip.Unmap().Is4() || !ip.IsGlobalUnicast() {
				continue
			}
			if _, err := in6AddrFlags(fd, iface.Name, ip); err != nil {
				t.Errorf("in6AddrFlags(%s, %s) = %v, want the kernel to answer", iface.Name, ip, err)
			}
		}
	}
}

func TestIn6AddrFlags_ShouldRefuseAnAddressTheInterfaceDoesNotHold(t *testing.T) {
	t.Parallel()

	fd, err := unix.Socket(unix.AF_INET6, unix.SOCK_DGRAM, 0)
	if err != nil {
		t.Skipf("no IPv6 socket on this machine: %v", err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })

	if _, err := in6AddrFlags(fd, "lo0", netip.MustParseAddr("2001:db8::dead")); err == nil {
		t.Error("in6AddrFlags on an address lo0 does not hold = nil error, want the kernel to refuse")
	}
}
