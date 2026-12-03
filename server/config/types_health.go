package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// unixPrefix marks a health.listen value as a Unix socket path.
const unixPrefix = "unix:"

// HealthConfig configures the health listener: a second, plain-HTTP
// listener that answers /healthz and /readyz in every run mode, sign
// included. It sits apart from the main listener so that a local probe
// (Docker HEALTHCHECK, systemd, an orchestrator) needs no TLS, no PROXY
// protocol header and no matching Host, and so that sign mode, which has
// no main listener, can be probed at all.
type HealthConfig struct {
	// Listen is where the health listener answers: a host and port such as
	// "127.0.0.1:8081", or "unix:" followed by an absolute socket path.
	// Empty, the default, leaves the listener off, so an upgrade never meets
	// a port something else already holds. Its /readyz names each failing
	// dependency and its error, so keep it on loopback or a socket unless a
	// prober elsewhere needs it; a start warns about any other address. Two
	// instances on one host, such as an API instance and a signer, need two
	// different values.
	Listen string `mapstructure:"listen" default:""`

	// CheckTimeout bounds each readiness check (database ping, NATS
	// connection state, CA key signature). A check that has not answered by
	// then fails, even one that is still running, so a hung HSM cannot hang
	// the probe.
	CheckTimeout time.Duration `mapstructure:"check_timeout" default:"3s"`
}

// Validate checks that Listen parses and CheckTimeout is positive.
func (h HealthConfig) Validate() error {
	if h.CheckTimeout <= 0 {
		return fmt.Errorf("health.check_timeout must be greater than zero, got %s", h.CheckTimeout)
	}
	if h.Listen == "" {
		return nil
	}
	if path, ok := strings.CutPrefix(h.Listen, unixPrefix); ok {
		if !filepath.IsAbs(path) {
			return fmt.Errorf("health.listen: socket path %q must be absolute", path)
		}
		return nil
	}
	_, port, err := net.SplitHostPort(h.Listen)
	if err != nil {
		return fmt.Errorf("health.listen %q: want host:port or unix:/path: %w", h.Listen, err)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 0 || n > 65535 {
		return fmt.Errorf("health.listen %q: port must be a number from 0 to 65535", h.Listen)
	}
	return nil
}

// Warnings advises against a health listener reachable from other hosts:
// its /readyz is unauthenticated and names each failing dependency and its
// error. A host name is warned about too, since it may resolve anywhere.
func (h HealthConfig) Warnings() []Warning {
	if h.Listen == "" || strings.HasPrefix(h.Listen, unixPrefix) {
		return nil
	}
	host, _, err := net.SplitHostPort(h.Listen)
	if err != nil {
		return nil
	}
	if addr, err := netip.ParseAddr(host); err == nil && addr.IsLoopback() {
		return nil
	}
	return []Warning{{
		Msg:   "health.listen is not a loopback address or socket: its /readyz is unauthenticated and names each failing dependency and its error",
		Attrs: []any{"listen", h.Listen},
	}}
}

// ListenAddress is the network ("tcp" or "unix") and address to listen on.
func (h HealthConfig) ListenAddress() (network, address string) {
	if path, ok := strings.CutPrefix(h.Listen, unixPrefix); ok {
		return "unix", path
	}
	return "tcp", h.Listen
}

// DialAddress is where a local probe reaches the listener: the listen
// address, except that a wildcard or empty host is dialled on loopback of
// the same family.
func (h HealthConfig) DialAddress() (network, address string) {
	network, address = h.ListenAddress()
	if network != "tcp" {
		return network, address
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return network, address
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	return network, net.JoinHostPort(host, port)
}

// ProbeAddress is DialAddress, or an error when the listener is off.
func (h HealthConfig) ProbeAddress() (network, address string, err error) {
	if h.Listen == "" {
		return "", "", errors.New("health.listen is empty, so the health listener is off: set health.listen (for example \"127.0.0.1:8081\") in the configuration and restart ssoosshd, or pass --address")
	}
	network, address = h.DialAddress()
	return network, address, nil
}
