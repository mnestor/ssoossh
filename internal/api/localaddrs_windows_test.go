//go:build windows

package api

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestDadFlags(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		state int32
		want  addressFlags
	}{
		{name: "should drop a deprecated address", state: windows.IpDadStateDeprecated, want: addressFlags{deprecated: true}},
		{name: "should keep a preferred address", state: windows.IpDadStatePreferred},
		{name: "should keep a tentative address", state: windows.IpDadStateTentative},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := dadFlags(tt.state); got != tt.want {
				t.Errorf("dadFlags(%d) = %+v, want %+v", tt.state, got, tt.want)
			}
		})
	}
}

// The real call must succeed on any Windows host: an error here would mean
// every deprecated address is reported as usable.
func TestAdapterIPv6Flags_ShouldReadTheAdapterList(t *testing.T) {
	t.Parallel()

	if _, err := adapterIPv6Flags(); err != nil {
		t.Fatalf("adapterIPv6Flags() = %v", err)
	}
}
