package service

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/mnestor/ssoossh/server/config"
	"github.com/mnestor/ssoossh/server/utils/errorresponses"
)

// TestParseReportedAddress pins the two forms a client may report and the
// canonical form each is stored in.
func TestParseReportedAddress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		in       string
		wantOK   bool
		wantAddr string
		wantStr  string
	}{
		{name: "should read a bare IPv4 address", in: "10.1.1.5", wantOK: true, wantAddr: "10.1.1.5", wantStr: "10.1.1.5"},
		{name: "should read an IPv4 address with its prefix, keeping host bits", in: "10.1.1.5/24", wantOK: true, wantAddr: "10.1.1.5", wantStr: "10.1.1.5/24"},
		{name: "should read an IPv6 address with its prefix", in: "2001:db8::5/64", wantOK: true, wantAddr: "2001:db8::5", wantStr: "2001:db8::5/64"},
		{name: "should unmap a bare IPv4-mapped address", in: "::ffff:10.1.1.5", wantOK: true, wantAddr: "10.1.1.5", wantStr: "10.1.1.5"},
		{name: "should unmap an IPv4-mapped prefix into the IPv4 range", in: "::ffff:10.1.1.5/120", wantOK: true, wantAddr: "10.1.1.5", wantStr: "10.1.1.5/24"},
		{name: "should refuse an IPv4-mapped prefix shorter than the mapping", in: "::ffff:10.1.1.5/64", wantOK: false},
		{name: "should drop a zone from a bare address", in: "fe80::1%eth0", wantOK: true, wantAddr: "fe80::1", wantStr: "fe80::1"},
		{name: "should refuse a value that is neither form", in: "not-an-ip", wantOK: false},
		{name: "should refuse an empty value", in: "", wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := parseReportedAddress(tt.in)
			if ok != tt.wantOK {
				t.Fatalf("got ok %v, want %v", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if got.Addr.String() != tt.wantAddr || got.String() != tt.wantStr {
				t.Errorf("got (%s, %s), want (%s, %s)", got.Addr, got, tt.wantAddr, tt.wantStr)
			}
		})
	}
}

// TestSourceAddressesInclude covers the union check CreateRequest runs
// before appending the observed address.
func TestSourceAddressesInclude(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		list []string
		ip   string
		want bool
	}{
		{name: "should match a bare entry", list: []string{"10.1.1.5"}, ip: "10.1.1.5", want: true},
		{name: "should match the address of a prefixed entry", list: []string{"10.1.1.5/24"}, ip: "10.1.1.5", want: true},
		{name: "should not match another address inside a prefixed entry", list: []string{"10.1.1.5/24"}, ip: "10.1.1.6", want: false},
		{name: "should match an IPv4-mapped observed address", list: []string{"10.1.1.5/24"}, ip: "::ffff:10.1.1.5", want: true},
		{name: "should compare an unparseable observed value as a string", list: []string{"weird"}, ip: "weird", want: true},
		{name: "should not match an unparseable value absent from the list", list: []string{"10.1.1.5"}, ip: "weird", want: false},
		{name: "should not match in an empty list", list: nil, ip: "10.1.1.5", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := sourceAddressesInclude(tt.list, tt.ip); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// testAxis is an enabled axis at the default ceilings.
func testAxis(mode string) sourceAddressAxisPolicy {
	return sourceAddressAxisPolicy{mode: mode, maxV4: 24, maxV6: 64, maxEntries: 8}
}

// TestSourceAddressAxisPolicy_ResolveSelection is the specification for what
// an approver may select on either axis. The candidates are a host reporting
// 10.1.1.5/24, 172.16.8.20/16 and 2001:db8::5/64, seen by the server from
// 203.0.113.9.
func TestSourceAddressAxisPolicy_ResolveSelection(t *testing.T) {
	t.Parallel()

	candidates := sourceAddressCandidates(
		[]string{"10.1.1.5/24", "172.16.8.20/16", "2001:db8::5/64", "not-an-ip"},
		"203.0.113.9",
	)

	tests := []struct {
		name      string
		policy    sourceAddressAxisPolicy
		selection []string
		want      []string
		wantErr   string
	}{
		{name: "should discard a selection on a disabled axis", policy: sourceAddressAxisPolicy{}, selection: []string{"10.1.1.5/32"}, want: nil},
		{name: "should accept an empty selection when optional", policy: testAxis("optional"), selection: nil, want: nil},
		{name: "should refuse an empty selection when required", policy: testAxis("required"), selection: nil, wantErr: "requires choosing at least one source-address pin network"},
		{name: "should accept a candidate as a single host", policy: testAxis("optional"), selection: []string{"10.1.1.5/32"}, want: []string{"10.1.1.5/32"}},
		{name: "should read a bare address as a single host", policy: testAxis("optional"), selection: []string{"10.1.1.5"}, want: []string{"10.1.1.5/32"}},
		{name: "should accept a candidate widened to the ceiling", policy: testAxis("optional"), selection: []string{"10.1.1.0/24"}, want: []string{"10.1.1.0/24"}},
		{name: "should mask a network written with host bits", policy: testAxis("optional"), selection: []string{"10.1.1.5/24"}, want: []string{"10.1.1.0/24"}},
		{name: "should refuse a candidate widened past the ceiling", policy: testAxis("optional"), selection: []string{"10.1.0.0/22"}, wantErr: "wider than the /24"},
		{name: "should accept a wider network under a looser ceiling", policy: sourceAddressAxisPolicy{mode: "optional", maxV4: 16, maxV6: 64, maxEntries: 8}, selection: []string{"10.1.0.0/22"}, want: []string{"10.1.0.0/22"}},
		{name: "should refuse a network containing no candidate", policy: testAxis("optional"), selection: []string{"10.2.0.0/24"}, wantErr: "contains none of the addresses"},
		{name: "should accept the observed address", policy: testAxis("optional"), selection: []string{"203.0.113.0/24"}, want: []string{"203.0.113.0/24"}},
		{name: "should accept a mix of reported and observed networks", policy: testAxis("optional"), selection: []string{"203.0.113.9/32", "10.1.1.0/24"}, want: []string{"10.1.1.0/24", "203.0.113.9/32"}},
		{name: "should accept an IPv6 candidate widened to its ceiling", policy: testAxis("optional"), selection: []string{"2001:db8::/64"}, want: []string{"2001:db8::/64"}},
		{name: "should refuse an IPv6 network wider than its ceiling", policy: testAxis("optional"), selection: []string{"2001:db8::/48"}, wantErr: "wider than the /64"},
		{name: "should refuse a default route", policy: testAxis("optional"), selection: []string{"0.0.0.0/0"}, wantErr: "wider than"},
		{name: "should refuse a value that is not a network", policy: testAxis("optional"), selection: []string{"10.1.1.0/33"}, wantErr: "is not a network"},
		{name: "should refuse the unparseable stored value as a network", policy: testAxis("optional"), selection: []string{"not-an-ip"}, wantErr: "is not a network"},
		{name: "should accept a network inside an allowed network", policy: sourceAddressAxisPolicy{mode: "optional", maxV4: 24, maxV6: 64, maxEntries: 8, allowed: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}, selection: []string{"10.1.1.0/24"}, want: []string{"10.1.1.0/24"}},
		{name: "should refuse a network outside every allowed network", policy: sourceAddressAxisPolicy{mode: "optional", maxV4: 24, maxV6: 64, maxEntries: 8, allowed: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}, selection: []string{"203.0.113.9/32"}, wantErr: "outside the networks"},
		{name: "should refuse a network wider than the allowed network it overlaps", policy: sourceAddressAxisPolicy{mode: "optional", maxV4: 16, maxV6: 64, maxEntries: 8, allowed: []netip.Prefix{netip.MustParsePrefix("10.1.1.0/25")}}, selection: []string{"10.1.0.0/16"}, wantErr: "outside the networks"},
		{name: "should collapse identical selections", policy: testAxis("optional"), selection: []string{"10.1.1.0/24", "10.1.1.5/24"}, want: []string{"10.1.1.0/24"}},
		{name: "should collapse a host inside a selected network", policy: testAxis("optional"), selection: []string{"10.1.1.5/32", "10.1.1.0/24"}, want: []string{"10.1.1.0/24"}},
		{name: "should sort IPv4 before IPv6", policy: testAxis("optional"), selection: []string{"2001:db8::/64", "172.16.8.0/24"}, want: []string{"172.16.8.0/24", "2001:db8::/64"}},
		{name: "should refuse more networks than max_entries after collapse", policy: sourceAddressAxisPolicy{mode: "optional", maxV4: 24, maxV6: 64, maxEntries: 1}, selection: []string{"10.1.1.0/24", "172.16.8.0/24"}, wantErr: "at most 1 networks"},
		{name: "should count max_entries after collapse", policy: sourceAddressAxisPolicy{mode: "optional", maxV4: 24, maxV6: 64, maxEntries: 1}, selection: []string{"10.1.1.5/32", "10.1.1.0/24"}, want: []string{"10.1.1.0/24"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.policy.resolveSelection(sourceAxisPin, tt.selection, candidates)
			if tt.wantErr != "" {
				var invalid *errorresponses.InvalidRequestError
				if !errors.As(err, &invalid) || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("got error %v, want an InvalidRequestError containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("got error %v, want nil", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// TestSourceAddressCandidates covers what a selection may be anchored to.
func TestSourceAddressCandidates(t *testing.T) {
	t.Parallel()

	got := sourceAddressCandidates([]string{"10.1.1.5/24", "weird", "203.0.113.9"}, "203.0.113.9")
	want := []netip.Addr{netip.MustParseAddr("10.1.1.5"), netip.MustParseAddr("203.0.113.9")}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestNewSourceAddressAxisPolicy covers parsing one axis at startup.
func TestNewSourceAddressAxisPolicy(t *testing.T) {
	t.Parallel()

	t.Run("should yield a disabled axis for a disabled mode", func(t *testing.T) {
		t.Parallel()
		p, err := newSourceAddressAxisPolicy(config.SourceAddressAxis{Mode: "disabled", AllowedNetworks: []string{"bad"}}, sourceAxisPin)
		if err != nil || p.enabled() {
			t.Errorf("got (%+v, %v), want a disabled axis and no error", p, err)
		}
	})
	t.Run("should mask allowed networks", func(t *testing.T) {
		t.Parallel()
		p, err := newSourceAddressAxisPolicy(config.SourceAddressAxis{Mode: "optional", MaxEntries: 8, AllowedNetworks: []string{"10.1.2.3/8"}}, sourceAxisPin)
		if err != nil || len(p.allowed) != 1 || p.allowed[0].String() != "10.0.0.0/8" {
			t.Errorf("got (%+v, %v), want allowed [10.0.0.0/8]", p, err)
		}
	})
	t.Run("should refuse an unparseable allowed network", func(t *testing.T) {
		t.Parallel()
		_, err := newSourceAddressAxisPolicy(config.SourceAddressAxis{Mode: "required", AllowedNetworks: []string{"bad"}}, sourceAxisRetrieval)
		if err == nil || !strings.Contains(err.Error(), "retrieval.allowed_networks[0]") {
			t.Errorf("got error %v, want one naming retrieval.allowed_networks[0]", err)
		}
	})
}
