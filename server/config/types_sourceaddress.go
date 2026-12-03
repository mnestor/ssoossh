package config

import (
	"fmt"
	"net/netip"
	"time"
)

// The three spellings of a source-address axis's mode.
const (
	// SourceAddressModeDisabled hides the picker; nothing is ever selected.
	SourceAddressModeDisabled = "disabled"
	// SourceAddressModeOptional lets the approver select none.
	SourceAddressModeOptional = "optional"
	// SourceAddressModeRequired makes the approver select at least one.
	SourceAddressModeRequired = "required"
)

// SourceAddressOptions configures the two source-address restrictions an
// approver may place on a service enrollment, each bounded here. They are
// independent: either, both or neither may be on. See
// docs/proposals/source-address-restrictions.md.
type SourceAddressOptions struct {
	// Pin writes the source-address critical option into every certificate
	// the enrollment produces. The target host's sshd enforces it, against
	// the address the service connects to that host from: under NAT that is
	// the host's own interface address, not the address ssoosshd observed.
	// Frozen at approval; changing it means a new enrollment.
	//
	// Running this and lifetime_policy.source_policy[].pin_source_address
	// together is a startup error: both write the same certificate option,
	// and the lifetime rule would overwrite the approver's choice.
	Pin SourceAddressAxis `mapstructure:"pin"`

	// Retrieval locks `service retrieve` to the networks the approver
	// chose, checked by ssoosshd against the address it observes on each
	// retrieve call. Never written into a certificate. A refused retrieval
	// answers like an unknown code, is recorded in the enrollment's
	// retrieval log, and can be mailed to the enrollment's owners.
	Retrieval SourceAddressRetrieval `mapstructure:"retrieval"`
}

// SourceAddressAxis bounds what an approver may select on one axis. Each
// selected network must contain an address the request carried (a host
// interface address or the address the server observed), must be no wider
// than max_expansion, and must sit inside allowed_networks when that is set.
type SourceAddressAxis struct {
	// Mode is one of disabled (the picker is not shown and nothing is
	// selected), optional (the approver may select none) or required
	// (approval needs at least one network). Required governs approval only: an enrollment
	// approved with nothing selected, including every enrollment approved
	// before this was turned on, stays unrestricted.
	Mode string `mapstructure:"mode" default:"disabled"`

	// MaxExpansion is the widest network an approver may turn one candidate
	// address into, per address family. The IPv6 default is a /64 because
	// a host with privacy addresses rotates through its own /64.
	MaxExpansion SourceAddressExpansion `mapstructure:"max_expansion"`

	// DefaultPrefix is the network the approval page prefills around each
	// candidate address, per address family. The defaults are the single
	// host: a service certificate belongs to one machine, not its subnet.
	// It may be no wider than MaxExpansion, and the host's reported link
	// is used instead when that is narrower.
	DefaultPrefix SourceAddressPrefix `mapstructure:"default_prefix"`

	// AllowedNetworks lists the only networks a selection may sit inside,
	// wherever it was widened from. Empty means no such bound; the expansion
	// ceiling still applies.
	AllowedNetworks []string `mapstructure:"allowed_networks" default:"[]"`

	// MaxEntries is the most networks one enrollment may carry on this axis
	// after overlapping selections collapse. On the pin it bounds the length
	// of the source-address option in every certificate.
	MaxEntries int `mapstructure:"max_entries" default:"8"`
}

// SourceAddressExpansion is a prefix-length floor per address family: a
// selection's prefix may be no shorter than this.
type SourceAddressExpansion struct {
	// IPv4 is the shortest IPv4 prefix length a selection may have, 8 to 32.
	IPv4 int `mapstructure:"ipv4" default:"24"`

	// IPv6 is the shortest IPv6 prefix length a selection may have, 32 to
	// 128.
	IPv6 int `mapstructure:"ipv6" default:"64"`
}

// SourceAddressPrefix is the prefix length the approval page prefills per
// address family.
type SourceAddressPrefix struct {
	// IPv4 is the prefilled IPv4 prefix length, from max_expansion.ipv4 to
	// 32.
	IPv4 int `mapstructure:"ipv4" default:"32"`

	// IPv6 is the prefilled IPv6 prefix length, from max_expansion.ipv6 to
	// 128.
	IPv6 int `mapstructure:"ipv6" default:"128"`
}

// SourceAddressRetrieval is the retrieval axis: the shared bounds plus who
// is told about a refusal.
type SourceAddressRetrieval struct {
	SourceAddressAxis `mapstructure:",squash"`

	// NotifyOnRefused mails the enrollment's owners when a retrieval is
	// refused because of where it came from. The gate refuses whether or not
	// mail is on.
	NotifyOnRefused bool `mapstructure:"notify_on_refused" default:"true"`

	// NotifyCooldown is the least time between two refusal mails for one
	// enrollment. Attempts inside it are still recorded in the retrieval
	// log; they just send nothing. Zero mails every refusal.
	NotifyCooldown time.Duration `mapstructure:"notify_cooldown,string" default:"1h"`
}

// Enabled reports whether the axis is shown to approvers at all. Only the
// two enabling spellings count, so an unset mode (a config built in code
// rather than loaded from defaults.yaml) reads as disabled.
func (a SourceAddressAxis) Enabled() bool {
	return a.Mode == SourceAddressModeOptional || a.Mode == SourceAddressModeRequired
}

// Validate checks both axes and the cooldown.
func (o SourceAddressOptions) Validate() error {
	if err := o.Pin.validate("pin"); err != nil {
		return err
	}
	if err := o.Retrieval.validate("retrieval"); err != nil {
		return err
	}
	if o.Retrieval.NotifyCooldown < 0 {
		return fmt.Errorf("cert_options.service.source_address.retrieval.notify_cooldown must not be negative (zero mails every refusal)")
	}
	return nil
}

// validate checks one axis. The ceilings are checked only on an enabled
// axis, since nothing reads them otherwise; the mode always is, so a typo
// cannot read as disabled. Unset is disabled, the same as Enabled reads it. The prefix-length floors (8 and 32) are what make
// a default-route selection unrepresentable rather than merely discouraged.
func (a SourceAddressAxis) validate(axis string) error {
	path := "cert_options.service.source_address." + axis
	switch a.Mode {
	case SourceAddressModeDisabled, "":
		return nil
	case SourceAddressModeOptional, SourceAddressModeRequired:
	default:
		return fmt.Errorf("%s.mode must be disabled, optional or required, not %q", path, a.Mode)
	}
	if a.MaxExpansion.IPv4 < 8 || a.MaxExpansion.IPv4 > 32 {
		return fmt.Errorf("%s.max_expansion.ipv4 must be between 8 and 32, not %d", path, a.MaxExpansion.IPv4)
	}
	if a.MaxExpansion.IPv6 < 32 || a.MaxExpansion.IPv6 > 128 {
		return fmt.Errorf("%s.max_expansion.ipv6 must be between 32 and 128, not %d", path, a.MaxExpansion.IPv6)
	}
	if a.DefaultPrefix.IPv4 < a.MaxExpansion.IPv4 || a.DefaultPrefix.IPv4 > 32 {
		return fmt.Errorf("%s.default_prefix.ipv4 must be between %d (max_expansion.ipv4) and 32, not %d", path, a.MaxExpansion.IPv4, a.DefaultPrefix.IPv4)
	}
	if a.DefaultPrefix.IPv6 < a.MaxExpansion.IPv6 || a.DefaultPrefix.IPv6 > 128 {
		return fmt.Errorf("%s.default_prefix.ipv6 must be between %d (max_expansion.ipv6) and 128, not %d", path, a.MaxExpansion.IPv6, a.DefaultPrefix.IPv6)
	}
	for i, cidr := range a.AllowedNetworks {
		if _, err := netip.ParsePrefix(cidr); err != nil {
			return fmt.Errorf("%s.allowed_networks[%d]: %q is not a CIDR network (e.g. 10.20.0.0/16): %w", path, i, cidr, err)
		}
	}
	if a.MaxEntries < 1 {
		return fmt.Errorf("%s.max_entries must be at least 1, not %d", path, a.MaxEntries)
	}
	return nil
}

// validatePinAgainstLifetimePolicy refuses the approver-chosen pin alongside
// the older pin_source_address rule on the service type. Both write
// RequestedOptions.SourceAddresses, and the lifetime engine runs second and
// replaces the list wholesale, so the approver's choice would be discarded
// without a trace. A startup error rather than a precedence rule.
func (c *CertOptionsService) validatePinAgainstLifetimePolicy() error {
	if !c.SourceAddress.Pin.Enabled() {
		return nil
	}
	for i, rule := range c.LifetimePolicy.SourcePolicy {
		if rule.PinSourceAddress {
			return fmt.Errorf("cert_options.service.source_address.pin is enabled, and cert_options.service.lifetime_policy.source_policy[%d] sets pin_source_address: both write the source-address option, so turn one off", i)
		}
	}
	return nil
}
