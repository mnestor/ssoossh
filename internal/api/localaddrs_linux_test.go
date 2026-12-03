//go:build linux

package api

import (
	"encoding/binary"
	"math"
	"net/netip"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// newAddrMessage builds one RTM_NEWADDR message the way the kernel frames
// it: an ifaddrmsg, then rtattrs padded to four bytes. ifaFlags is the
// 8-bit ifa_flags field; ifaFlags32, when non-nil, is sent as IFA_FLAGS.
func newAddrMessage(family uint8, addr netip.Addr, ifaFlags uint8, ifaFlags32 *uint32) syscall.NetlinkMessage {
	data := []byte{family, 64, ifaFlags, 0, 2, 0, 0, 0}
	attr := func(typ uint16, value []byte) {
		n := 4 + len(value)
		if n > math.MaxUint16 {
			panic("rtattr too long")
		}
		hdr := make([]byte, 4)
		binary.NativeEndian.PutUint16(hdr[0:], uint16(n))
		binary.NativeEndian.PutUint16(hdr[2:], typ)
		data = append(data, hdr...)
		data = append(data, value...)
		for len(data)%4 != 0 {
			data = append(data, 0)
		}
	}
	attr(unix.IFA_ADDRESS, addr.AsSlice())
	if ifaFlags32 != nil {
		v := make([]byte, 4)
		binary.NativeEndian.PutUint32(v, *ifaFlags32)
		attr(unix.IFA_FLAGS, v)
	}
	return syscall.NetlinkMessage{Header: syscall.NlMsghdr{Type: syscall.RTM_NEWADDR}, Data: data}
}

func TestParseIfAddrMessages(t *testing.T) {
	t.Parallel()

	u32 := func(v uint32) *uint32 { return &v }
	stable := netip.MustParseAddr("2001:db8::5")
	temp := netip.MustParseAddr("2001:db8::a1b2")
	old := netip.MustParseAddr("2001:db8::c3")
	wide := netip.MustParseAddr("2001:db8::d4")

	got := parseIfAddrMessages([]syscall.NetlinkMessage{
		newAddrMessage(syscall.AF_INET6, stable, 0, u32(0)),
		newAddrMessage(syscall.AF_INET6, temp, unix.IFA_F_TEMPORARY, nil),
		newAddrMessage(syscall.AF_INET6, old, unix.IFA_F_TEMPORARY|unix.IFA_F_DEPRECATED, nil),
		// IFA_FLAGS is authoritative: it carries bits ifa_flags cannot.
		newAddrMessage(syscall.AF_INET6, wide, 0, u32(unix.IFA_F_DEPRECATED)),
		newAddrMessage(syscall.AF_INET, netip.MustParseAddr("10.1.1.5"), unix.IFA_F_TEMPORARY, nil),
		{Header: syscall.NlMsghdr{Type: syscall.RTM_NEWADDR}, Data: []byte{syscall.AF_INET6}},
		{Header: syscall.NlMsghdr{Type: syscall.NLMSG_DONE}},
	})

	want := map[netip.Addr]addressFlags{
		stable: {},
		temp:   {temporary: true},
		old:    {temporary: true, deprecated: true},
		wide:   {deprecated: true},
	}
	if len(got) != len(want) {
		t.Errorf("got %d addresses %v, want %d", len(got), got, len(want))
	}
	for addr, w := range want {
		if g, ok := got[addr]; !ok || g != w {
			t.Errorf("flags for %s = %+v (present %v), want %+v", addr, g, ok, w)
		}
	}
}

// The real dump must parse on any Linux host, with or without IPv6
// addresses: an error here would mean every address silently counts as
// stable.
func TestIPv6Flags_ShouldReadTheKernelDump(t *testing.T) {
	t.Parallel()

	rib, err := syscall.NetlinkRIB(syscall.RTM_GETADDR, syscall.AF_INET6)
	if err != nil {
		t.Skipf("netlink unavailable here: %v", err)
	}
	if _, err := syscall.ParseNetlinkMessage(rib); err != nil {
		t.Fatalf("ParseNetlinkMessage on the kernel's own dump = %v", err)
	}
}
