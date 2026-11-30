package service

import (
	"testing"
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
