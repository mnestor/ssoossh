package config

import (
	"path/filepath"
	"testing"
	"time"
)

// The listener is off unless configured: on by default, an upgrade could stop
// ssoosshd starting on any host where its port was already taken.
func TestNewConfig_ShouldLeaveTheHealthListenerOffByDefault(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "ssoosshd.yaml")
	writeFile(t, path, `ssh_key: "test-key-material"`)
	cc := newTestCommand()
	if err := cc.Flags().Set("config", path); err != nil {
		t.Fatalf("failed to set --config flag: %v", err)
	}

	c, err := Load(cc)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if c.Health.Listen != "" {
		t.Errorf("got health.listen %q, want it empty (off)", c.Health.Listen)
	}
	if c.Health.CheckTimeout != 3*time.Second {
		t.Errorf("got health.check_timeout %v, want 3s", c.Health.CheckTimeout)
	}
}

func TestHealthConfig_Validate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		cfg     HealthConfig
		wantErr bool
	}{
		{name: "should accept a loopback TCP address", cfg: HealthConfig{Listen: "127.0.0.1:8081", CheckTimeout: time.Second}},
		{name: "should accept an IPv6 loopback address", cfg: HealthConfig{Listen: "[::1]:8081", CheckTimeout: time.Second}},
		{name: "should accept a Unix socket", cfg: HealthConfig{Listen: "unix:/run/ssoossh/health.sock", CheckTimeout: time.Second}},
		{name: "should accept an empty address, which turns the listener off", cfg: HealthConfig{Listen: "", CheckTimeout: time.Second}},
		{name: "should refuse an address with no port", cfg: HealthConfig{Listen: "127.0.0.1", CheckTimeout: time.Second}, wantErr: true},
		{name: "should refuse a port out of range", cfg: HealthConfig{Listen: "127.0.0.1:70000", CheckTimeout: time.Second}, wantErr: true},
		{name: "should refuse a relative Unix socket path", cfg: HealthConfig{Listen: "unix:health.sock", CheckTimeout: time.Second}, wantErr: true},
		{name: "should refuse a zero check timeout", cfg: HealthConfig{Listen: "127.0.0.1:8081"}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.cfg.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("got error %v, want error: %v", err, tt.wantErr)
			}
		})
	}
}

func TestHealthConfig_Warnings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		listen       string
		wantWarnings int
	}{
		{name: "should not warn about a loopback address", listen: "127.0.0.1:8081"},
		{name: "should not warn about a Unix socket", listen: "unix:/run/ssoossh/health.sock"},
		{name: "should not warn when the listener is off", listen: ""},
		{name: "should warn about an address every interface answers on", listen: "0.0.0.0:8081", wantWarnings: 1},
		{name: "should warn about a routable address", listen: "192.0.2.10:8081", wantWarnings: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := HealthConfig{Listen: tt.listen, CheckTimeout: time.Second}.Warnings()
			if len(got) != tt.wantWarnings {
				t.Errorf("got %d warnings %v, want %d", len(got), got, tt.wantWarnings)
			}
		})
	}
}

func TestHealthConfig_DialAddress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		listen      string
		wantNetwork string
		wantAddress string
	}{
		{name: "should dial a loopback address as given", listen: "127.0.0.1:8081", wantNetwork: "tcp", wantAddress: "127.0.0.1:8081"},
		{name: "should dial IPv4 loopback for the IPv4 wildcard", listen: "0.0.0.0:8081", wantNetwork: "tcp", wantAddress: "127.0.0.1:8081"},
		{name: "should dial IPv6 loopback for the IPv6 wildcard", listen: "[::]:8081", wantNetwork: "tcp", wantAddress: "[::1]:8081"},
		{name: "should dial loopback for an empty host", listen: ":8081", wantNetwork: "tcp", wantAddress: "127.0.0.1:8081"},
		{name: "should dial a Unix socket by path", listen: "unix:/run/ssoossh/health.sock", wantNetwork: "unix", wantAddress: "/run/ssoossh/health.sock"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			network, address := HealthConfig{Listen: tt.listen}.DialAddress()
			if network != tt.wantNetwork || address != tt.wantAddress {
				t.Errorf("got %s %s, want %s %s", network, address, tt.wantNetwork, tt.wantAddress)
			}
		})
	}
}

func TestHealthConfig_ListenAddress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		listen      string
		wantNetwork string
		wantAddress string
	}{
		{name: "should listen on TCP for a host and port", listen: "127.0.0.1:8081", wantNetwork: "tcp", wantAddress: "127.0.0.1:8081"},
		{name: "should listen on a Unix socket for a unix: address", listen: "unix:/run/ssoossh/health.sock", wantNetwork: "unix", wantAddress: "/run/ssoossh/health.sock"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			network, address := HealthConfig{Listen: tt.listen}.ListenAddress()
			if network != tt.wantNetwork || address != tt.wantAddress {
				t.Errorf("got %s %s, want %s %s", network, address, tt.wantNetwork, tt.wantAddress)
			}
		})
	}
}
