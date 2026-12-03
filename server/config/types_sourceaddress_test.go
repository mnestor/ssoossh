package config

import (
	"strings"
	"testing"
	"time"
)

// validAxis is an enabled axis with every ceiling at its default, so a case
// changes only the field it is about.
func validAxis(mode string) SourceAddressAxis {
	return SourceAddressAxis{
		Mode:          mode,
		MaxExpansion:  SourceAddressExpansion{IPv4: 24, IPv6: 64},
		DefaultPrefix: SourceAddressPrefix{IPv4: 32, IPv6: 128},
		MaxEntries:    8,
	}
}

// TestSourceAddressOptions_Validate is the specification for the startup
// checks on cert_options.service.source_address.
func TestSourceAddressOptions_Validate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(o *SourceAddressOptions)
		wantErr string
	}{
		{name: "should accept both axes disabled", mutate: func(*SourceAddressOptions) {}},
		{name: "should accept an unset mode as disabled", mutate: func(o *SourceAddressOptions) { o.Pin.Mode = "" }},
		{name: "should accept an optional pin", mutate: func(o *SourceAddressOptions) { o.Pin = validAxis(SourceAddressModeOptional) }},
		{name: "should accept a required retrieval lock", mutate: func(o *SourceAddressOptions) { o.Retrieval.SourceAddressAxis = validAxis(SourceAddressModeRequired) }},
		{name: "should reject an unknown mode", mutate: func(o *SourceAddressOptions) { o.Pin.Mode = "on" }, wantErr: "pin.mode must be disabled, optional or required"},
		{name: "should reject an unknown retrieval mode", mutate: func(o *SourceAddressOptions) { o.Retrieval.Mode = "Required" }, wantErr: "retrieval.mode"},
		{name: "should not check the ceilings of a disabled axis", mutate: func(o *SourceAddressOptions) { o.Pin.MaxExpansion.IPv4 = 0 }},
		{name: "should reject an IPv4 ceiling below 8", mutate: func(o *SourceAddressOptions) {
			o.Pin = validAxis(SourceAddressModeOptional)
			o.Pin.MaxExpansion.IPv4 = 7
		}, wantErr: "max_expansion.ipv4 must be between 8 and 32"},
		{name: "should reject an IPv4 ceiling above 32", mutate: func(o *SourceAddressOptions) {
			o.Pin = validAxis(SourceAddressModeOptional)
			o.Pin.MaxExpansion.IPv4 = 33
		}, wantErr: "max_expansion.ipv4"},
		{name: "should accept the IPv4 boundaries", mutate: func(o *SourceAddressOptions) {
			o.Pin = validAxis(SourceAddressModeOptional)
			o.Pin.MaxExpansion.IPv4 = 8
			o.Retrieval.SourceAddressAxis = validAxis(SourceAddressModeOptional)
			o.Retrieval.MaxExpansion.IPv4 = 32
		}},
		{name: "should reject an IPv6 ceiling below 32", mutate: func(o *SourceAddressOptions) {
			o.Pin = validAxis(SourceAddressModeOptional)
			o.Pin.MaxExpansion.IPv6 = 31
		}, wantErr: "max_expansion.ipv6 must be between 32 and 128"},
		{name: "should reject an IPv6 ceiling above 128", mutate: func(o *SourceAddressOptions) {
			o.Pin = validAxis(SourceAddressModeOptional)
			o.Pin.MaxExpansion.IPv6 = 129
		}, wantErr: "max_expansion.ipv6"},
		{name: "should reject an IPv4 default prefix wider than the ceiling", mutate: func(o *SourceAddressOptions) {
			o.Pin = validAxis(SourceAddressModeOptional)
			o.Pin.DefaultPrefix.IPv4 = 23
		}, wantErr: "pin.default_prefix.ipv4 must be between 24 (max_expansion.ipv4) and 32, not 23"},
		{name: "should reject an IPv4 default prefix above 32", mutate: func(o *SourceAddressOptions) {
			o.Pin = validAxis(SourceAddressModeOptional)
			o.Pin.DefaultPrefix.IPv4 = 33
		}, wantErr: "default_prefix.ipv4"},
		{name: "should reject an IPv6 default prefix wider than the ceiling", mutate: func(o *SourceAddressOptions) {
			o.Retrieval.SourceAddressAxis = validAxis(SourceAddressModeOptional)
			o.Retrieval.DefaultPrefix.IPv6 = 56
		}, wantErr: "retrieval.default_prefix.ipv6 must be between 64 (max_expansion.ipv6) and 128, not 56"},
		{name: "should reject an IPv6 default prefix above 128", mutate: func(o *SourceAddressOptions) {
			o.Pin = validAxis(SourceAddressModeOptional)
			o.Pin.DefaultPrefix.IPv6 = 129
		}, wantErr: "default_prefix.ipv6"},
		{name: "should accept a default prefix equal to the ceiling", mutate: func(o *SourceAddressOptions) {
			o.Pin = validAxis(SourceAddressModeOptional)
			o.Pin.DefaultPrefix = SourceAddressPrefix{IPv4: 24, IPv6: 64}
		}},
		{name: "should not check the default prefix of a disabled axis", mutate: func(o *SourceAddressOptions) { o.Pin.DefaultPrefix.IPv4 = 0 }},
		{name: "should accept parseable allowed networks", mutate: func(o *SourceAddressOptions) {
			o.Pin = validAxis(SourceAddressModeOptional)
			o.Pin.AllowedNetworks = []string{"10.0.0.0/8", "2001:db8::/32"}
		}},
		{name: "should reject an allowed network that is not a CIDR", mutate: func(o *SourceAddressOptions) {
			o.Pin = validAxis(SourceAddressModeOptional)
			o.Pin.AllowedNetworks = []string{"10.0.0.0/8", "10.1.1.5"}
		}, wantErr: "allowed_networks[1]"},
		{name: "should reject max_entries below 1", mutate: func(o *SourceAddressOptions) { o.Pin = validAxis(SourceAddressModeOptional); o.Pin.MaxEntries = 0 }, wantErr: "max_entries must be at least 1"},
		{name: "should reject a negative cooldown", mutate: func(o *SourceAddressOptions) { o.Retrieval.NotifyCooldown = -time.Second }, wantErr: "notify_cooldown"},
		{name: "should accept a zero cooldown", mutate: func(o *SourceAddressOptions) { o.Retrieval.NotifyCooldown = 0 }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			o := SourceAddressOptions{
				Pin:       SourceAddressAxis{Mode: SourceAddressModeDisabled},
				Retrieval: SourceAddressRetrieval{SourceAddressAxis: SourceAddressAxis{Mode: SourceAddressModeDisabled}, NotifyCooldown: time.Hour},
			}
			tt.mutate(&o)
			err := o.Validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("got error %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("got error %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestSourceAddressAxis_Enabled pins that only the two enabling spellings
// turn an axis on.
func TestSourceAddressAxis_Enabled(t *testing.T) {
	t.Parallel()

	for mode, want := range map[string]bool{
		SourceAddressModeDisabled: false,
		"":                        false,
		SourceAddressModeOptional: true,
		SourceAddressModeRequired: true,
	} {
		if got := (SourceAddressAxis{Mode: mode}).Enabled(); got != want {
			t.Errorf("mode %q: got Enabled() %v, want %v", mode, got, want)
		}
	}
}

// TestCertificateOptions_Validate_ShouldRefuseBothPinMechanisms covers the
// startup error between the approver-chosen pin and pin_source_address.
func TestCertificateOptions_Validate_ShouldRefuseBothPinMechanisms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		pinMode string
		pinRule bool
		wantErr bool
	}{
		{name: "should refuse an enabled pin alongside pin_source_address", pinMode: SourceAddressModeOptional, pinRule: true, wantErr: true},
		{name: "should accept a disabled pin alongside pin_source_address", pinMode: SourceAddressModeDisabled, pinRule: true},
		{name: "should accept an enabled pin with no pin_source_address rule", pinMode: SourceAddressModeRequired, pinRule: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := validCertificateOptions()
			c.Service.SourceAddress.Pin = validAxis(tt.pinMode)
			c.Service.LifetimePolicy.SourcePolicy = []SourcePolicyEntry{
				{CIDR: "10.0.0.0/8"},
				{CIDR: "192.168.0.0/16", PinSourceAddress: tt.pinRule},
			}
			err := c.Validate()
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "source_policy[1] sets pin_source_address") {
					t.Errorf("got error %v, want the pin conflict naming source_policy[1]", err)
				}
				return
			}
			if err != nil {
				t.Errorf("got error %v, want nil", err)
			}
		})
	}
}
