package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"

	"github.com/mnestor/ssoossh/server/config"
	"github.com/mnestor/ssoossh/server/model"
	"github.com/mnestor/ssoossh/server/utils/errorresponses"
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

// withReportedAddresses returns opts with both reported lists normalized
// (see normalizeSourceAddresses) and sourceIP, the observed address, unioned
// into SourceAddresses unless either list already holds it. An address in
// both lists is kept only as stable: a client claiming both has said
// nothing reliable about rotation, and stable is the answer clients gave
// before temporary addresses were reported at all.
//
// An observed address the client reported as temporary stays in the
// temporary list. A privacy host sends from its temporary address, so that
// is usually what ssoosshd observes, and the approval page needs to know it
// rotates to say so.
func withReportedAddresses(opts RequestedOptions, sourceIP string) RequestedOptions {
	opts.SourceAddresses = normalizeSourceAddresses(opts.SourceAddresses)
	var temporary []string
	for _, entry := range normalizeSourceAddresses(opts.TemporarySourceAddresses) {
		addr := entry
		if r, ok := parseReportedAddress(entry); ok {
			addr = r.Addr.String()
		}
		if !sourceAddressesInclude(opts.SourceAddresses, addr) {
			temporary = append(temporary, entry)
		}
	}
	opts.TemporarySourceAddresses = temporary
	if sourceIP != "" && !sourceAddressesInclude(opts.SourceAddresses, sourceIP) &&
		!sourceAddressesInclude(opts.TemporarySourceAddresses, sourceIP) {
		opts.SourceAddresses = append(opts.SourceAddresses, sourceIP)
	}
	return opts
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

// The two source-address axes, as named in config and in approval errors.
const (
	sourceAxisPin       = "pin"
	sourceAxisRetrieval = "retrieval"
)

// sourceAddressAxisPolicy is one source-address axis of
// cert_options.service.source_address, parsed once at startup. The zero
// value is a disabled axis.
type sourceAddressAxisPolicy struct {
	mode       string
	maxV4      int
	maxV6      int
	defaultV4  int
	defaultV6  int
	allowed    []netip.Prefix
	maxEntries int
}

// newSourceAddressAxisPolicy parses one axis. axis names it in errors.
func newSourceAddressAxisPolicy(a config.SourceAddressAxis, axis string) (sourceAddressAxisPolicy, error) {
	if !a.Enabled() {
		return sourceAddressAxisPolicy{}, nil
	}
	allowed, err := parseAllowedNetworks(a.AllowedNetworks, "cert_options.service.source_address."+axis+".allowed_networks")
	if err != nil {
		return sourceAddressAxisPolicy{}, err
	}
	for i, n := range allowed {
		allowed[i] = n.Masked()
	}
	return sourceAddressAxisPolicy{
		mode:       a.Mode,
		maxV4:      a.MaxExpansion.IPv4,
		maxV6:      a.MaxExpansion.IPv6,
		defaultV4:  a.DefaultPrefix.IPv4,
		defaultV6:  a.DefaultPrefix.IPv6,
		allowed:    allowed,
		maxEntries: a.MaxEntries,
	}, nil
}

// enabled reports whether approvers are offered this axis.
func (p sourceAddressAxisPolicy) enabled() bool {
	return p.mode == config.SourceAddressModeOptional || p.mode == config.SourceAddressModeRequired
}

// sourceAddressCandidates returns the addresses a request carried: every
// parseable entry of its stored SourceAddresses and TemporarySourceAddresses
// (the host's reported interfaces, with the observed address already
// unioned in by CreateRequest) plus the observed address itself, in case an
// older row lacks it. These are the only addresses a selection may be
// anchored to. A temporary address is a candidate like a stable one: pinning
// its whole subnet is the fix for a host that sends from rotating
// addresses.
func sourceAddressCandidates(stored []string, observed string) []netip.Addr {
	var out []netip.Addr
	add := func(a netip.Addr) {
		if a.IsValid() && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	for _, s := range stored {
		if r, ok := parseReportedAddress(s); ok {
			add(r.Addr)
		}
	}
	if r, ok := parseReportedAddress(observed); ok {
		add(r.Addr)
	}
	return out
}

// resolveSelection validates an approver's networks for this axis and
// returns them collapsed, sorted and in canonical masked form, ready to
// store. Everything is re-derived from candidates and configuration; the
// submitted values are never trusted. On a disabled axis the selection is
// discarded, whatever was sent.
//
// Each network must:
//  1. parse, as a CIDR or a bare address (a single host);
//  2. contain one of candidates, so widening is only ever anchored to
//     something the request carried;
//  3. be no wider than the axis's max_expansion for its family;
//  4. sit inside one of allowed_networks, when any are configured.
//
// A network inside another selected network is dropped, which leaves the
// covered set unchanged. The result must then fit in max_entries.
func (p sourceAddressAxisPolicy) resolveSelection(axis string, selection []string, candidates []netip.Addr) ([]string, error) {
	if !p.enabled() {
		return nil, nil
	}
	if len(selection) == 0 {
		if p.mode == config.SourceAddressModeRequired {
			return nil, &errorresponses.InvalidRequestError{Reason: fmt.Sprintf("approving this service certificate requires choosing at least one source-address %s network", axis)}
		}
		return nil, nil
	}

	nets := make([]netip.Prefix, 0, len(selection))
	for _, s := range selection {
		n, err := p.checkNetwork(s, candidates)
		if err != nil {
			return nil, &errorresponses.InvalidRequestError{Reason: fmt.Sprintf("source-address %s network %q: %s", axis, s, err)}
		}
		nets = append(nets, n)
	}

	nets = collapsePrefixes(nets)
	if len(nets) > p.maxEntries {
		return nil, &errorresponses.InvalidRequestError{Reason: fmt.Sprintf("source-address %s allows at most %d networks, and %d were chosen", axis, p.maxEntries, len(nets))}
	}
	out := make([]string, len(nets))
	for i, n := range nets {
		out[i] = n.String()
	}
	return out, nil
}

// checkNetwork applies rules 1 to 4 of resolveSelection to one submitted
// value, returning it masked. The error text is shown to the approver.
func (p sourceAddressAxisPolicy) checkNetwork(s string, candidates []netip.Addr) (netip.Prefix, error) {
	r, ok := parseReportedAddress(s)
	if !ok {
		return netip.Prefix{}, errors.New("is not a network (e.g. 10.1.1.0/24) or an address")
	}
	n := r.Link
	if !n.IsValid() {
		n = netip.PrefixFrom(r.Addr, r.Addr.BitLen())
	}
	n = n.Masked()

	if !slices.ContainsFunc(candidates, n.Contains) {
		return netip.Prefix{}, errors.New("contains none of the addresses this request came from or reported")
	}
	floor := p.maxV6
	if n.Addr().Is4() {
		floor = p.maxV4
	}
	if n.Bits() < floor {
		return netip.Prefix{}, fmt.Errorf("is wider than the /%d this server allows", floor)
	}
	if len(p.allowed) > 0 && !slices.ContainsFunc(p.allowed, func(a netip.Prefix) bool {
		return a.Bits() <= n.Bits() && a.Contains(n.Addr())
	}) {
		return netip.Prefix{}, errors.New("is outside the networks this server allows")
	}
	return n, nil
}

// collapsePrefixes sorts nets (IPv4 before IPv6, then by address, then
// widest first) and drops every network that equals or sits inside one kept
// before it. The same selection therefore always stores the same value.
// Masked prefixes either nest or do not overlap, so a network inside another
// always sorts after it.
func collapsePrefixes(nets []netip.Prefix) []netip.Prefix {
	sorted := slices.Clone(nets)
	slices.SortFunc(sorted, func(a, b netip.Prefix) int {
		if c := a.Addr().Compare(b.Addr()); c != 0 {
			return c
		}
		return a.Bits() - b.Bits()
	})
	out := sorted[:0]
	for _, n := range sorted {
		if slices.ContainsFunc(out, func(kept netip.Prefix) bool {
			return kept.Bits() <= n.Bits() && kept.Contains(n.Addr())
		}) {
			continue
		}
		out = append(out, n)
	}
	return out
}

// requestCandidates returns the addresses req carried, read from its stored
// requested options. Called at approval, before those options are replaced
// by the narrowed set. A row whose options do not decode still offers its
// observed address.
func requestCandidates(req model.CertificateRequest) []netip.Addr {
	var stored RequestedOptions
	if err := json.Unmarshal([]byte(req.RequestedOptions), &stored); err != nil {
		return sourceAddressCandidates(nil, req.SourceIP)
	}
	return sourceAddressCandidates(append(stored.SourceAddresses, stored.TemporarySourceAddresses...), req.SourceIP)
}

// SourceAddressAxisSettings is one source-address axis as an approver's
// browser needs it: enough to render the picker and check a value before it
// is sent. The server re-checks everything on approve regardless.
type SourceAddressAxisSettings struct {
	Mode             string
	MaxExpansionIPv4 int
	MaxExpansionIPv6 int
	// DefaultPrefixIPv4 and DefaultPrefixIPv6 are what the page prefills
	// around each candidate address.
	DefaultPrefixIPv4 int
	DefaultPrefixIPv6 int
	AllowedNetworks   []string
	MaxEntries        int
}

// SourceAddressPolicy is both axes of cert_options.service.source_address.
type SourceAddressPolicy struct {
	Pin       SourceAddressAxisSettings
	Retrieval SourceAddressAxisSettings
}

// describe renders the axis for the approval page. A disabled axis reports
// only its mode.
func (p sourceAddressAxisPolicy) describe() SourceAddressAxisSettings {
	if !p.enabled() {
		return SourceAddressAxisSettings{Mode: config.SourceAddressModeDisabled}
	}
	allowed := make([]string, len(p.allowed))
	for i, n := range p.allowed {
		allowed[i] = n.String()
	}
	return SourceAddressAxisSettings{
		Mode:              p.mode,
		MaxExpansionIPv4:  p.maxV4,
		MaxExpansionIPv6:  p.maxV6,
		DefaultPrefixIPv4: p.defaultV4,
		DefaultPrefixIPv6: p.defaultV6,
		AllowedNetworks:   allowed,
		MaxEntries:        p.maxEntries,
	}
}

// sourceSelections is an approver's validated source-address choices for
// one service approval.
type sourceSelections struct {
	// pinEnabled records whether the pin axis was on, which decides whether
	// pin replaces the certificate's source-address list at all.
	pinEnabled bool
	pin        []string
	retrieval  []string
}

// resolveSourceSelections validates both axes of selection against the
// addresses req carried and this type's configuration.
func (p *certTypePolicy) resolveSourceSelections(req model.CertificateRequest, selection ApprovalSelection) (sourceSelections, error) {
	candidates := requestCandidates(req)
	pin, err := p.sourcePin.resolveSelection(sourceAxisPin, selection.SourceAddressPin, candidates)
	if err != nil {
		return sourceSelections{}, err
	}
	retrieval, err := p.sourceRetrieval.resolveSelection(sourceAxisRetrieval, selection.RetrievalNetworks, candidates)
	if err != nil {
		return sourceSelections{}, err
	}
	return sourceSelections{pinEnabled: p.sourcePin.enabled(), pin: pin, retrieval: retrieval}, nil
}

// applyPin makes the approver's pin the certificate's source-address
// option. Only when the axis is on: off, the list stays whatever the
// lifetime engine left (its pin_source_address rule, or nothing). Config
// refuses both at once, so the engine cannot have set it when the axis is
// on.
func (s sourceSelections) applyPin(narrowed RequestedOptions) RequestedOptions {
	if s.pinEnabled {
		narrowed.SourceAddresses = s.pin
	}
	return narrowed
}

// retrievalJSON is the retrieval lock as stored on the enrollment, or nil
// for no lock.
func (s sourceSelections) retrievalJSON() *string {
	if len(s.retrieval) == 0 {
		return nil
	}
	b, err := json.Marshal(s.retrieval)
	if err != nil {
		// not covered: a []string, so json.Marshal cannot fail on it.
		return nil
	}
	v := string(b)
	return &v
}

// decodeRetrievalLock reads a stored retrieval lock: no networks for no
// lock (nil, empty or an empty array), and an error for a value that is not
// a JSON array of CIDRs. The one reader for enforcement and display, so the
// two cannot disagree about what a stored value means.
func decodeRetrievalLock(stored *string) ([]netip.Prefix, error) {
	if stored == nil || *stored == "" {
		return nil, nil
	}
	var cidrs []string
	if err := json.Unmarshal([]byte(*stored), &cidrs); err != nil {
		return nil, fmt.Errorf("decode retrieval lock: %w", err)
	}
	nets := make([]netip.Prefix, len(cidrs))
	for i, c := range cidrs {
		n, err := netip.ParsePrefix(c)
		if err != nil {
			return nil, fmt.Errorf("decode retrieval lock: %q: %w", c, err)
		}
		nets[i] = n
	}
	return nets, nil
}

// retrievalLockPermits reports whether sourceIP may redeem an enrollment
// whose stored lock is stored. No lock permits everything, whatever the
// current configuration says: configuration governs what may be approved,
// never a decision already made. A lock that does not decode refuses
// everything, since reading it as no lock would silently lift a
// restriction somebody chose; an address that does not parse is refused by
// any lock.
func retrievalLockPermits(stored *string, sourceIP string) (bool, error) {
	nets, err := decodeRetrievalLock(stored)
	if err != nil {
		return false, err
	}
	if len(nets) == 0 {
		return true, nil
	}
	addr, err := netip.ParseAddr(sourceIP)
	if err != nil {
		return false, nil
	}
	addr = addr.WithZone("").Unmap()
	return slices.ContainsFunc(nets, func(n netip.Prefix) bool { return n.Contains(addr) }), nil
}

// RetrievalLockUnreadable stands in for the networks of a stored retrieval
// lock that does not decode. Such a lock refuses every address (see
// retrievalLockPermits), so it must not read as no lock anywhere it is shown.
const RetrievalLockUnreadable = "unreadable lock: every address is refused"
