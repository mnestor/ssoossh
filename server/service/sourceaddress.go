package service

import (
	"net/netip"
)

// reportedAddress is one entry of RequestedOptions.SourceAddresses read back
// into its parts. A client reports either a bare address ("10.1.1.5", older
// clients and pam_ssoossh) or an address with its interface's prefix length
// ("10.1.1.5/24", host bits kept). Addr is the candidate address in either
// case; Link is the reported network, valid only when a prefix was sent.
type reportedAddress struct {
	Addr netip.Addr
	Link netip.Prefix
}

// parseReportedAddress reads one reported entry. ok is false for a value that
// is neither form; such a value is kept in the stored list as an audit fact
// (see normalizeSourceAddresses) but is never a candidate. An IPv4-mapped
// IPv6 address is unmapped so it compares equal to the same address reported
// as IPv4, and its prefix length is moved into the IPv4 range with it. A zone
// is dropped: it names an interface on the client and means nothing here.
func parseReportedAddress(s string) (reportedAddress, bool) {
	if p, err := netip.ParsePrefix(s); err == nil {
		addr, bits := p.Addr(), p.Bits()
		if addr.Is4In6() {
			if bits < 96 {
				return reportedAddress{}, false
			}
			addr, bits = addr.Unmap(), bits-96
		}
		return reportedAddress{Addr: addr, Link: netip.PrefixFrom(addr, bits)}, true
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return reportedAddress{}, false
	}
	return reportedAddress{Addr: addr.WithZone("").Unmap()}, true
}

// String renders the entry in its canonical stored form: "ip/prefix" when a
// link was reported, the bare address otherwise.
func (r reportedAddress) String() string {
	if r.Link.IsValid() {
		return r.Link.String()
	}
	return r.Addr.String()
}

// normalizeSourceAddresses returns addrs with link-local addresses and
// repeats removed, preserving first-seen order, with each parseable entry in
// its canonical form (see reportedAddress.String).
//
// Link-local (fe80::/10, 169.254.0.0/16) is dropped because it is meaningful
// only within a single link: it cannot support a source-address restriction,
// and it identifies nothing to a host the certificate is presented to. It is
// also the main source of repeats, since net.IP.String() drops the IPv6 zone
// and one address derived from a single MAC then arrives identically from
// every interface carrying it.
//
// Repeats are judged by address, not by string: "10.1.1.5" and "10.1.1.5/24"
// are one candidate. The entry that carries a link wins, wherever it falls,
// since it says strictly more about the host.
//
// A value that does not parse is kept rather than discarded: it says
// something about the client that sent it, and this is an audit record
// before it is a policy input. Only what is positively identified as
// link-local is removed. Unparseable values are deduped by string.
//
// Linear scan rather than a map: this is one machine's interface addresses,
// so a handful of entries at most, and keeping the caller's order keeps the
// persisted value readable.
func normalizeSourceAddresses(addrs []string) []string {
	if len(addrs) == 0 {
		return addrs
	}
	out := make([]string, 0, len(addrs))
	parsed := make([]reportedAddress, 0, len(addrs))
	for _, a := range addrs {
		r, ok := parseReportedAddress(a)
		if !ok {
			if !containsUnparsed(out, parsed, a) {
				out = append(out, a)
				parsed = append(parsed, reportedAddress{})
			}
			continue
		}
		if r.Addr.IsLinkLocalUnicast() {
			continue
		}
		if i := indexOfAddr(parsed, r.Addr); i >= 0 {
			if !parsed[i].Link.IsValid() && r.Link.IsValid() {
				parsed[i] = r
				out[i] = r.String()
			}
			continue
		}
		out = append(out, r.String())
		parsed = append(parsed, r)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// indexOfAddr returns the index of the parsed entry whose address is addr,
// or -1. Unparsed placeholders carry the zero Addr, which no real address
// equals.
func indexOfAddr(parsed []reportedAddress, addr netip.Addr) int {
	for i, p := range parsed {
		if p.Addr.IsValid() && p.Addr == addr {
			return i
		}
	}
	return -1
}

// containsUnparsed reports whether raw already stands in out as an
// unparseable entry.
func containsUnparsed(out []string, parsed []reportedAddress, raw string) bool {
	for i, o := range out {
		if !parsed[i].Addr.IsValid() && o == raw {
			return true
		}
	}
	return false
}

// sourceAddressesInclude reports whether ip is already one of the addresses
// in list, bare or with a prefix. ip is the server-observed source address;
// when it does not parse, it is compared as a string, which is how the
// stored list treats an unparseable value.
func sourceAddressesInclude(list []string, ip string) bool {
	want, err := netip.ParseAddr(ip)
	for _, entry := range list {
		if err != nil {
			if entry == ip {
				return true
			}
			continue
		}
		if r, ok := parseReportedAddress(entry); ok && r.Addr == want.WithZone("").Unmap() {
			return true
		}
	}
	return false
}
