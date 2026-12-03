//go:build linux

package api

import (
	"encoding/binary"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

// ipv6Flags reads every IPv6 address's IFA_F_* flags in one netlink
// RTM_GETADDR dump. Addresses are keyed alone, not with their interface:
// the kernel answers by interface index, and one address held by two
// interfaces carries the same lifetime on both.
func ipv6Flags() (flagLookup, func()) {
	var flags map[netip.Addr]addressFlags
	if rib, err := syscall.NetlinkRIB(syscall.RTM_GETADDR, syscall.AF_INET6); err == nil {
		if msgs, err := syscall.ParseNetlinkMessage(rib); err == nil {
			flags = parseIfAddrMessages(msgs)
		}
	}
	return func(_ string, addr netip.Addr) addressFlags { return flags[addr] }, func() {}
}

// parseIfAddrMessages maps each IPv6 address in an RTM_GETADDR dump to its
// temporary and deprecated flags. Anything that is not a well-formed IPv6
// RTM_NEWADDR is skipped.
func parseIfAddrMessages(msgs []syscall.NetlinkMessage) map[netip.Addr]addressFlags {
	out := make(map[netip.Addr]addressFlags)
	for i := range msgs {
		if addr, flags, ok := parseIfAddrMessage(&msgs[i]); ok {
			out[addr] = addressFlags{
				temporary:  flags&unix.IFA_F_TEMPORARY != 0,
				deprecated: flags&unix.IFA_F_DEPRECATED != 0,
			}
		}
	}
	return out
}

// parseIfAddrMessage reads one message's address and IFA_F_* flags.
// ifa_flags holds only the low eight bits, so the 32-bit IFA_FLAGS
// attribute wins when the kernel sends it.
func parseIfAddrMessage(m *syscall.NetlinkMessage) (netip.Addr, uint32, bool) {
	if m.Header.Type != syscall.RTM_NEWADDR || len(m.Data) < syscall.SizeofIfAddrmsg || m.Data[0] != syscall.AF_INET6 {
		return netip.Addr{}, 0, false
	}
	attrs, err := syscall.ParseNetlinkRouteAttr(m)
	if err != nil {
		return netip.Addr{}, 0, false
	}
	flags := uint32(m.Data[2])
	var addr netip.Addr
	for _, a := range attrs {
		switch a.Attr.Type {
		case unix.IFA_ADDRESS, unix.IFA_LOCAL:
			if ip, ok := netip.AddrFromSlice(a.Value); ok && !addr.IsValid() {
				addr = ip
			}
		case unix.IFA_FLAGS:
			if len(a.Value) == 4 {
				flags = binary.NativeEndian.Uint32(a.Value)
			}
		}
	}
	return addr, flags, addr.IsValid()
}
