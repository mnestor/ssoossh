//go:build darwin

package api

import (
	"encoding/binary"
	"net/netip"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// macOS ioctl values from <netinet6/in6_var.h>, which golang.org/x/sys does
// not carry. siocgifaflagIn6 is _IOWR('i', 73, struct in6_ifreq), and
// in6IfreqSize is sizeof(struct in6_ifreq), both read from the SDK with a C
// compiler: the request size is encoded in the ioctl number, so the two must
// agree or the kernel refuses the call.
const (
	siocgifaflagIn6   = 0xc1206949
	in6IfreqSize      = 288
	in6IffDeprecated  = 0x0010
	in6IffTemporary   = 0x0080
	in6IfreqUnionOff  = 16 // after ifr_name[IFNAMSIZ]
	sockaddrIn6Len    = 28
	sockaddrIn6AddrAt = 8 // sin6_len, sin6_family, sin6_port, sin6_flowinfo
)

// ipv6Flags asks the kernel for each address's IN6_IFF_* flags with
// SIOCGIFAFLAG_IN6 on one AF_INET6 socket, closed by the returned func.
func ipv6Flags() (flagLookup, func()) {
	fd, err := unix.Socket(unix.AF_INET6, unix.SOCK_DGRAM, 0)
	if err != nil {
		// not covered: opening a datagram socket fails only on a host
		// with no IPv6 stack, which no test machine is.
		return func(string, netip.Addr) addressFlags { return addressFlags{} }, func() {}
	}
	lookup := func(iface string, addr netip.Addr) addressFlags {
		flags, err := in6AddrFlags(fd, iface, addr)
		if err != nil {
			return addressFlags{}
		}
		return addressFlags{
			temporary:  flags&in6IffTemporary != 0,
			deprecated: flags&in6IffDeprecated != 0,
		}
	}
	return lookup, func() { _ = unix.Close(fd) }
}

// in6AddrFlags returns the IN6_IFF_* flags of addr on the interface named
// iface. The request carries the address as a sockaddr_in6 in the
// in6_ifreq union, and the kernel answers ifru_flags6 in its place.
func in6AddrFlags(fd int, iface string, addr netip.Addr) (uint32, error) {
	var req [in6IfreqSize]byte
	if len(iface) >= unix.IFNAMSIZ {
		return 0, unix.EINVAL
	}
	copy(req[:], iface)
	sa := req[in6IfreqUnionOff:]
	sa[0] = sockaddrIn6Len
	sa[1] = unix.AF_INET6
	a16 := addr.As16()
	copy(sa[sockaddrIn6AddrAt:], a16[:])

	// syscall rather than x/sys/unix: x/sys marks its darwin syscall numbers
	// deprecated in favour of libSystem wrappers, and has none for this
	// ioctl. Both route through libc's syscall(), so the call is the same.
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), siocgifaflagIn6, uintptr(unsafe.Pointer(&req[0]))); errno != 0 {
		return 0, errno
	}
	return binary.NativeEndian.Uint32(req[in6IfreqUnionOff:]), nil
}
