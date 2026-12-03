package api

import (
	"net"
	"net/netip"
	"slices"
	"testing"
)

// parseReported reads one LocalInterfaceAddresses entry back the way the
// server does: as "ip/prefix", returning the address part.
func parseReported(t *testing.T, a string) (netip.Addr, bool) {
	t.Helper()
	p, err := netip.ParsePrefix(a)
	if err != nil {
		t.Errorf("got %q, want an ip/prefix value: %v", a, err)
		return netip.Addr{}, false
	}
	return p.Addr(), true
}

// TestLocalInterfaceAddresses_ShouldReturnParseableNonLoopbackAddresses runs
// against the real network stack (no mock — net.Interfaces() has no
// interface seam in the standard library worth introducing for this), so it
// can't assert a fixed count: what's available depends on the machine
// running the test. It asserts the two properties that must always hold —
// every returned string is a valid ip/prefix, and none of them is loopback,
// which is exactly what LocalInterfaceAddresses is documented to filter out.
func TestLocalInterfaceAddresses_ShouldReturnParseableNonLoopbackAddresses(t *testing.T) {
	t.Parallel()

	for _, a := range LocalInterfaceAddresses().all() {
		ip, ok := parseReported(t, a)
		if !ok {
			continue
		}
		if ip.IsLoopback() {
			t.Errorf("got loopback address %q, want it filtered out", a)
		}
	}
}

// TestLocalInterfaceAddresses_ShouldNotPanicWhenCalledRepeatedly is a
// light smoke test: this is called once per certificate request, so it
// should behave the same way on every call.
func TestLocalInterfaceAddresses_ShouldNotPanicWhenCalledRepeatedly(t *testing.T) {
	t.Parallel()

	for range 3 {
		_ = LocalInterfaceAddresses()
	}
}

// TestLocalInterfaceAddresses_ShouldNotRepeatAnAddress guards the case that
// crashed the approval page: net.IP.String() drops an IPv6 zone, so one
// link-local address can be reported by several interfaces as the same
// string. The result is documented as a set, so no value may repeat.
//
// Like the tests above this runs against the real stack, so it asserts the
// property rather than a fixed list — a machine with a single interface
// still exercises it, just trivially.
func TestLocalInterfaceAddresses_ShouldNotRepeatAnAddress(t *testing.T) {
	t.Parallel()

	addrs := LocalInterfaceAddresses().all()
	seen := make(map[string]bool, len(addrs))
	for _, a := range addrs {
		if seen[a] {
			t.Errorf("got %q more than once, want each address at most once in %v", a, addrs)
		}
		seen[a] = true
	}
}

// TestLocalInterfaceAddresses_ShouldNotReturnLinkLocalAddresses covers the
// other half of the filter: fe80::/10 and 169.254.0.0/16 are reachable only
// on one link, so they can neither carry a source-address restriction nor
// identify this machine to a host the certificate is presented to.
func TestLocalInterfaceAddresses_ShouldNotReturnLinkLocalAddresses(t *testing.T) {
	t.Parallel()

	for _, a := range LocalInterfaceAddresses().all() {
		p, err := netip.ParsePrefix(a)
		if err != nil {
			continue // covered by the parseability test above
		}
		ip := p.Addr()
		if ip.IsLinkLocalUnicast() {
			t.Errorf("got link-local address %q, want it filtered out", a)
		}
	}
}

// TestFormatInterfaceAddress is the specification for the "ip/prefix" form
// the server reads back: host bits kept, IPv4 unmapped, malformed input
// refused rather than guessed at.
func TestFormatInterfaceAddress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		ipNet  *net.IPNet
		want   string
		wantOK bool
	}{
		{
			name:   "should keep the host bits of an IPv4 address with its prefix",
			ipNet:  &net.IPNet{IP: net.ParseIP("10.1.1.5").To4(), Mask: net.CIDRMask(24, 32)},
			want:   "10.1.1.5/24",
			wantOK: true,
		},
		{
			name:   "should unmap an IPv4 address held in 16-byte form",
			ipNet:  &net.IPNet{IP: net.ParseIP("192.168.1.20"), Mask: net.CIDRMask(22, 32)},
			want:   "192.168.1.20/22",
			wantOK: true,
		},
		{
			name:   "should render an IPv6 address with its prefix",
			ipNet:  &net.IPNet{IP: net.ParseIP("2001:db8::5"), Mask: net.CIDRMask(64, 128)},
			want:   "2001:db8::5/64",
			wantOK: true,
		},
		{
			name:   "should render a host route as a full-length prefix",
			ipNet:  &net.IPNet{IP: net.ParseIP("203.0.113.9").To4(), Mask: net.CIDRMask(32, 32)},
			want:   "203.0.113.9/32",
			wantOK: true,
		},
		{
			name:   "should refuse a non-canonical mask",
			ipNet:  &net.IPNet{IP: net.ParseIP("10.1.1.5").To4(), Mask: net.IPv4Mask(255, 0, 255, 0)},
			wantOK: false,
		},
		{
			name:   "should refuse an IPv4 address carrying an IPv6-length mask",
			ipNet:  &net.IPNet{IP: net.ParseIP("10.1.1.5").To4(), Mask: net.CIDRMask(64, 128)},
			wantOK: false,
		},
		{
			name:   "should refuse an IP of the wrong length",
			ipNet:  &net.IPNet{IP: net.IP{10, 1, 1}, Mask: net.CIDRMask(24, 32)},
			wantOK: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := formatInterfaceAddress(tt.ipNet)
			if ok != tt.wantOK || got != tt.want {
				t.Errorf("got (%q, %v), want (%q, %v)", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// TestAppendInterfaceAddresses covers the per-address filter with fixed
// input, which the real-stack tests above can only assert as properties.
func TestAppendInterfaceAddresses(t *testing.T) {
	t.Parallel()

	ipNet := func(cidr string) *net.IPNet {
		ip, n, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatalf("bad fixture %q: %v", cidr, err)
		}
		n.IP = ip
		return n
	}
	// flagged answers the OS flag lookup from a fixed table, keyed by
	// interface name and address, the way the per-OS readers are asked.
	flagged := func(table map[string]addressFlags) flagLookup {
		return func(iface string, addr netip.Addr) addressFlags {
			return table[iface+" "+addr.String()]
		}
	}

	tests := []struct {
		name  string
		start LocalAddresses
		in    []net.Addr
		flags map[string]addressFlags
		want  LocalAddresses
	}{
		{
			name: "should keep usable addresses with their prefixes in order",
			in:   []net.Addr{ipNet("10.1.1.5/24"), ipNet("2001:db8::5/64")},
			want: LocalAddresses{Stable: []string{"10.1.1.5/24", "2001:db8::5/64"}},
		},
		{
			name: "should skip loopback and link-local addresses",
			in:   []net.Addr{ipNet("127.0.0.1/8"), ipNet("::1/128"), ipNet("fe80::1/64"), ipNet("169.254.1.1/16"), ipNet("10.1.1.5/24")},
			want: LocalAddresses{Stable: []string{"10.1.1.5/24"}},
		},
		{
			name: "should skip an address that is not an IPNet",
			in:   []net.Addr{&net.IPAddr{IP: net.ParseIP("10.1.1.5")}},
		},
		{
			name: "should skip an address with a non-canonical mask",
			in:   []net.Addr{&net.IPNet{IP: net.ParseIP("10.1.1.5").To4(), Mask: net.IPv4Mask(255, 0, 255, 0)}},
		},
		{
			name:  "should not repeat an address already gathered from another interface",
			start: LocalAddresses{Stable: []string{"10.1.1.5/24"}},
			in:    []net.Addr{ipNet("10.1.1.5/24"), ipNet("10.2.0.9/16")},
			want:  LocalAddresses{Stable: []string{"10.1.1.5/24", "10.2.0.9/16"}},
		},
		{
			name:  "should list a temporary address apart from the stable ones",
			in:    []net.Addr{ipNet("2001:db8::5/64"), ipNet("2001:db8::a1b2/64")},
			flags: map[string]addressFlags{"en0 2001:db8::a1b2": {temporary: true}},
			want:  LocalAddresses{Stable: []string{"2001:db8::5/64"}, Temporary: []string{"2001:db8::a1b2/64"}},
		},
		{
			name: "should drop a deprecated address, temporary or not",
			in:   []net.Addr{ipNet("2001:db8::5/64"), ipNet("2001:db8::c3/64"), ipNet("2001:db8:1::5/64")},
			flags: map[string]addressFlags{
				"en0 2001:db8::c3":  {temporary: true, deprecated: true},
				"en0 2001:db8:1::5": {deprecated: true},
			},
			want: LocalAddresses{Stable: []string{"2001:db8::5/64"}},
		},
		{
			name:  "should not repeat a temporary address already gathered",
			start: LocalAddresses{Temporary: []string{"2001:db8::a1b2/64"}},
			in:    []net.Addr{ipNet("2001:db8::a1b2/64")},
			flags: map[string]addressFlags{"en0 2001:db8::a1b2": {temporary: true}},
			want:  LocalAddresses{Temporary: []string{"2001:db8::a1b2/64"}},
		},
		// Privacy addresses are an IPv6 mechanism; the OS is not asked about
		// an IPv4 address, so a stray answer cannot hide one.
		{
			name:  "should never ask about or flag an IPv4 address",
			in:    []net.Addr{ipNet("10.1.1.5/24")},
			flags: map[string]addressFlags{"en0 10.1.1.5": {temporary: true, deprecated: true}},
			want:  LocalAddresses{Stable: []string{"10.1.1.5/24"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := tt.start
			got.appendInterface("en0", tt.in, flagged(tt.flags))
			if !slices.Equal(got.Stable, tt.want.Stable) || !slices.Equal(got.Temporary, tt.want.Temporary) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
