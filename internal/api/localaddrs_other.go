//go:build !linux && !darwin && !windows

package api

import "net/netip"

// ipv6Flags has no reader on this OS, so every address counts as stable.
func ipv6Flags() (flagLookup, func()) {
	return func(string, netip.Addr) addressFlags { return addressFlags{} }, func() {}
}
