package api

import (
	"net"
	"net/netip"
	"slices"
)

// LocalInterfaceAddresses returns the caller's own non-loopback IP addresses,
// gathered from every up network interface. Used to populate
// RequestedOptions.SourceAddresses so ssoosshd can union them with the
// address it observes the request coming from — a client behind NAT has a
// private local address that downstream hosts see when it connects, which is
// not the address ssoosshd sees when it mints the certificate. See
// https://mnestor.github.io/ssoossh/internals/design-brief/'s "Certificate
// lifetime policy".
//
// Link-local addresses (fe80::/10, 169.254.0.0/16) are left out along with
// loopback. They are meaningful only within a single link, so they can
// neither support a source-address restriction nor identify this machine to
// anything a certificate would be presented to — and because net.IP.String()
// drops the IPv6 zone, one link-local address derived from a single MAC
// arrives identically from every interface carrying it (a bridge and its
// member, docker0 and its veths).
//
// Each entry is the address with its interface's prefix length, such as
// "10.1.1.5/24" (see formatInterfaceAddress). The prefix lets the approval
// page offer the host's real link as the default network for a
// source-address restriction instead of making the approver guess it.
//
// The result is a set: the server treats SourceAddresses as a union when it
// folds in the observed source IP, and a repeat would be stored, displayed,
// and matched against for no gain.
//
// Best-effort: any error enumerating interfaces or addresses is swallowed
// and yields however much of the list was gathered before the failure
// (possibly empty) — this is audit/policy-support metadata, never a
// precondition for issuance.
func LocalInterfaceAddresses() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		// not covered: net.Interfaces() reads the OS network stack
		// directly, and this function takes no seam to substitute it, so a
		// failure cannot be induced from a test.
		return nil
	}

	var addrs []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		ifaceAddrs, err := iface.Addrs()
		if err != nil {
			// not covered: as above, one interface's Addrs() failing needs
			// the OS network stack to fail.
			continue
		}
		addrs = appendInterfaceAddresses(addrs, ifaceAddrs)
	}
	return addrs
}

// appendInterfaceAddresses adds each usable address in ifaceAddrs to addrs
// in "ip/prefix" form, skipping loopback, link-local, anything that is not a
// *net.IPNet, and anything already present. Split out of
// LocalInterfaceAddresses so the filtering can be tested without the OS
// network stack.
func appendInterfaceAddresses(addrs []string, ifaceAddrs []net.Addr) []string {
	for _, a := range ifaceAddrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() {
			continue
		}
		addr, ok := formatInterfaceAddress(ipNet)
		if !ok {
			continue
		}
		if !slices.Contains(addrs, addr) {
			addrs = append(addrs, addr)
		}
	}
	return addrs
}

// formatInterfaceAddress renders an interface address as "ip/prefix", keeping
// the host bits: 10.1.1.5 on a /24 is "10.1.1.5/24", not "10.1.1.0/24". The
// server reads the address back from it as the candidate and the prefix as
// the link it sits on. An IPv4 address held in 16-byte form is unmapped, so
// it reads as IPv4 with an IPv4 prefix length. ok is false when the IP or
// mask cannot be represented, or the mask is non-canonical.
func formatInterfaceAddress(ipNet *net.IPNet) (string, bool) {
	addr, ok := netip.AddrFromSlice(ipNet.IP)
	if !ok {
		return "", false
	}
	addr = addr.Unmap()
	ones, bits := ipNet.Mask.Size()
	if bits == 0 || bits != addr.BitLen() {
		return "", false
	}
	return netip.PrefixFrom(addr, ones).String(), true
}
