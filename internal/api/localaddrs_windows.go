//go:build windows

package api

import (
	"errors"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ipv6Flags reads every IPv6 unicast address's DAD state in one
// GetAdaptersAddresses call. Addresses are keyed alone, as on Linux.
//
// Only deprecated is reported here. Windows documents no field that tells a
// temporary address from the stable one: with RandomizeIdentifiers, the
// default, the stable address's suffix is random too, so SuffixOrigin
// cannot be trusted to mark only temporaries. A temporary address is
// therefore reported as stable, as before #307, rather than risk calling a
// stable address rotating.
func ipv6Flags() (flagLookup, func()) {
	flags, err := adapterIPv6Flags()
	if err != nil {
		// Best-effort, as LocalInterfaceAddresses documents: with no
		// flags, every address counts as usable.
		flags = nil
	}
	return func(_ string, addr netip.Addr) addressFlags { return flags[addr] }, func() {}
}

// adapterIPv6Flags maps each IPv6 unicast address to its flags, growing the
// buffer as GetAdaptersAddresses asks.
func adapterIPv6Flags() (map[netip.Addr]addressFlags, error) {
	size := uint32(15 * 1024)
	for range 3 {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_INET6,
			windows.GAA_FLAG_SKIP_ANYCAST|windows.GAA_FLAG_SKIP_MULTICAST|windows.GAA_FLAG_SKIP_DNS_SERVER,
			0, first, &size)
		if errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out := make(map[netip.Addr]addressFlags)
		for a := first; a != nil; a = a.Next {
			for u := a.FirstUnicastAddress; u != nil; u = u.Next {
				if ip, ok := netip.AddrFromSlice(u.Address.IP()); ok {
					out[ip.Unmap()] = dadFlags(u.DadState)
				}
			}
		}
		return out, nil
	}
	// not covered: the adapter list would have to outgrow the size the
	// previous call asked for, three times in a row.
	return nil, windows.ERROR_BUFFER_OVERFLOW
}

// dadFlags reads an address's duplicate-address-detection state.
func dadFlags(dadState int32) addressFlags {
	return addressFlags{deprecated: dadState == windows.IpDadStateDeprecated}
}
