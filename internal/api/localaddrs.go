package api

import (
	"net"
	"net/netip"
	"slices"
)

// LocalAddresses are the caller's own interface addresses, each in
// "ip/prefix" form (see formatInterfaceAddress), split by how long they
// last. Stable becomes RequestedOptions.SourceAddresses and Temporary
// RequestedOptions.TemporarySourceAddresses.
type LocalAddresses struct {
	// Stable addresses keep their value while the host keeps its network.
	Stable []string
	// Temporary are IPv6 privacy addresses (RFC 8981). The OS replaces them
	// within about a day, and by default sends new connections from them,
	// so the approval page shows them as rotating instead of pinning them.
	Temporary []string
}

// all is every address, stable first.
func (l LocalAddresses) all() []string {
	return append(slices.Clone(l.Stable), l.Temporary...)
}

// addressFlags is what the OS says about one IPv6 address's lifetime.
type addressFlags struct {
	temporary  bool
	deprecated bool
}

// flagLookup answers addressFlags for an address on the named interface. A
// lookup that cannot tell answers the zero value, a stable address.
type flagLookup func(iface string, addr netip.Addr) addressFlags

// LocalInterfaceAddresses returns the caller's own non-loopback IP addresses,
// gathered from every up network interface. Used to populate
// RequestedOptions.SourceAddresses so ssoosshd can union them with the
// address it observes the request coming from: a client behind NAT has a
// private local address that downstream hosts see when it connects, which is
// not the address ssoosshd sees when it mints the certificate. See
// https://mnestor.github.io/ssoossh/internals/design-brief/'s "Certificate
// lifetime policy".
//
// Link-local addresses (fe80::/10, 169.254.0.0/16) are left out along with
// loopback. They are meaningful only within a single link, so they can
// neither support a source-address restriction nor identify this machine to
// anything a certificate would be presented to, and because net.IP.String()
// drops the IPv6 zone, one link-local address derived from a single MAC
// arrives identically from every interface carrying it (a bridge and its
// member, docker0 and its veths).
//
// Deprecated IPv6 addresses are left out too: the OS no longer starts
// connections from them, and with privacy addresses a host holds several at
// once, enough to crowd the approval page past its max_entries. Temporary
// ones are kept apart in Temporary. net.Interface.Addrs carries neither
// flag, so each OS is asked separately (ipv6Flags).
//
// Each entry keeps its interface's prefix length, such as "10.1.1.5/24".
// The prefix lets the approval page offer the host's real link as the
// default network for a source-address restriction instead of making the
// approver guess it.
//
// Each list is a set, and no address is in both: the server treats them as
// a union when it folds in the observed source IP, and a repeat would be
// stored, displayed, and matched against for no gain.
//
// Best-effort: any error enumerating interfaces, addresses or flags is
// swallowed and yields however much was gathered before the failure
// (possibly nothing), and an address whose flags cannot be read counts as
// stable. This is audit/policy-support metadata, never a precondition for
// issuance.
func LocalInterfaceAddresses() LocalAddresses {
	var out LocalAddresses
	ifaces, err := net.Interfaces()
	if err != nil {
		// not covered: net.Interfaces() reads the OS network stack
		// directly, and this function takes no seam to substitute it, so a
		// failure cannot be induced from a test.
		return out
	}
	lookup, done := ipv6Flags()
	defer done()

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
		out.appendInterface(iface.Name, ifaceAddrs, lookup)
	}
	return out
}

// appendInterface adds each usable address in ifaceAddrs, from the
// interface named iface, in "ip/prefix" form: temporary IPv6 addresses to
// Temporary, the rest to Stable. It skips loopback, link-local, deprecated,
// anything that is not a *net.IPNet, and anything already present. Split
// out of LocalInterfaceAddresses so the filtering can be tested without the
// OS network stack.
func (l *LocalAddresses) appendInterface(iface string, ifaceAddrs []net.Addr, lookup flagLookup) {
	for _, a := range ifaceAddrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() || ipNet.IP.IsLinkLocalUnicast() {
			continue
		}
		addr, ok := formatInterfaceAddress(ipNet)
		if !ok || slices.Contains(l.Stable, addr) || slices.Contains(l.Temporary, addr) {
			continue
		}
		var flags addressFlags
		if ip, ok := netip.AddrFromSlice(ipNet.IP); ok && !ip.Unmap().Is4() {
			flags = lookup(iface, ip)
		}
		switch {
		case flags.deprecated:
		case flags.temporary:
			l.Temporary = append(l.Temporary, addr)
		default:
			l.Stable = append(l.Stable, addr)
		}
	}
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
