package cmd

// Test methodology: Tests verify CLI command creation and flag configuration.
// Tests do not run in parallel (tests may modify environment). Uses table-
// driven tests where appropriate. Helper functions generate test data
// (config files, SSH keys).

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mnestor/ssoossh/server/testutil"
	"github.com/mnestor/ssoossh/test/testdb"
)

func TestNewCommand_ShouldSetUseToSsoosshd(t *testing.T) {
	t.Parallel()

	c := NewCommand()
	if c.Use() != "ssoosshd" {
		t.Errorf("got Use %q, want %q", c.Use(), "ssoosshd")
	}
}

func TestNewCommand_ShouldRegisterConfigFlag(t *testing.T) {
	t.Parallel()

	c := NewCommand()
	flag := c.PersistentFlags().Lookup("config")
	if flag == nil {
		t.Fatal("expected a --config persistent flag to be registered")
	}
	if flag.Shorthand != "c" {
		t.Errorf("got shorthand %q, want %q", flag.Shorthand, "c")
	}
	if flag.DefValue != "" {
		t.Errorf("got default value %q, want empty string", flag.DefValue)
	}
}

func TestNewCommand_ShouldRegisterVersionCommand(t *testing.T) {
	t.Parallel()

	c := NewCommand()
	found, _, err := c.Find([]string{"version"})
	if err != nil {
		t.Fatalf("expected to find a version subcommand, got error: %v", err)
	}
	if found.Name() != "version" {
		t.Errorf("got name %q, want %q", found.Name(), "version")
	}
}

func TestNewCommand_VersionShouldRunWithoutBootstrap(t *testing.T) {
	t.Parallel()

	// version must not require --config or a reachable OIDC provider --
	// it's the diagnostic a bug reporter runs precisely when those are
	// broken. Version stamping is wired in .goreleaser.yml via internal/version.
	c := NewCommand()
	c.SetArgs([]string{"version"})
	// c.Command().Execute(), not c.Execute(): the latter is this package's
	// own wrapper (below) and calls os.Exit(1) on error, which would kill
	// the test process instead of failing the test.
	if err := c.Command().Execute(); err != nil {
		t.Fatalf("expected version to run without error, got %v", err)
	}
}

func TestNewCommand_ShouldReturnDistinctCommandInstances(t *testing.T) {
	t.Parallel()

	c1 := NewCommand()
	c2 := NewCommand()

	if c1 == c2 {
		t.Fatal("expected NewCommand to return a fresh instance each call")
	}
	// Setting a flag on one instance must not leak into the other, i.e.
	// each command owns its own independent flag set.
	if err := c1.PersistentFlags().Set("config", "/tmp/one.yaml"); err != nil {
		t.Fatalf("failed to set flag on c1: %v", err)
	}
	if got, err := c2.PersistentFlags().GetString("config"); err != nil || got != "" {
		t.Errorf("expected c2's config flag to be unaffected, got %q (err %v)", got, err)
	}
}

// writeServerTestConfig writes a minimal, valid ssoosshd config (port 0, a
// fresh database on the run's test backend, freshly generated CA key) and
// returns its path.
func writeServerTestConfig(t *testing.T) string {
	t.Helper()

	provider, connection := testdb.Connection(t)

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("failed to generate ed25519 key: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "test-key")
	if err != nil {
		t.Fatalf("failed to marshal private key: %v", err)
	}
	keyPEM := strings.TrimRight(string(pem.EncodeToMemory(block)), "\n")

	oidcSrv := testutil.NewTestOIDCProvider(t)

	// authentication: is a top-level config key (config.Config.AuthConfig),
	// a sibling of http: — not nested under it. redirect_url isn't a
	// config field at all: it's derived from http.public_url (see
	// service.NewAuthService's doc comment).
	content := `http:
  address: 127.0.0.1
  port: 0
  public_url: https://ssoossh.example.com
health:
  listen: 127.0.0.1:0
authentication:
  client_id: test-client
  provider_url: "` + oidcSrv.URL + `"
  fields:
    username: sub
db:
  provider: ` + provider + `
  connection_string: ` + strconv.Quote(connection) + `
ssh_key: |
  ` + strings.ReplaceAll(keyPEM, "\n", "\n  ") + "\n"

	path := filepath.Join(t.TempDir(), "ssoosshd.yaml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("failed to write config file: %v", err)
	}
	return path
}

// writeSignerTestConfig is writeServerTestConfig with the health listener on
// healthAddr and the NATS backend at natsURL, for running `sign`.
func writeSignerTestConfig(t *testing.T, healthAddr, natsURL string) string {
	t.Helper()

	raw, err := os.ReadFile(writeServerTestConfig(t))
	if err != nil {
		t.Fatalf("failed to read config file: %v", err)
	}
	content := strings.Replace(string(raw), "listen: 127.0.0.1:0", "listen: "+healthAddr, 1)
	content += "pubsub:\n  backend: nats\n  nats:\n    url: " + strconv.Quote(natsURL) + "\n"
	// Validation wants the mTLS files to exist; empty ones are enough, since
	// a signer that gets as far as loading them has passed the health bind.
	dir := t.TempDir()
	for _, key := range []string{"cert_file", "key_file", "ca_file"} {
		file := filepath.Join(dir, key+".pem")
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatalf("failed to write %s: %v", key, err)
		}
		content += "    " + key + ": " + strconv.Quote(file) + "\n"
	}
	path := filepath.Join(dir, "ssoosshd-sign.yaml")
	//nolint:gosec // G703: path is this test's own TempDir; the "taint" is the config it just wrote and read back
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatalf("failed to write config file: %v", err)
	}
	return path
}

// saveSlogDefault snapshots slog's default logger and restores it when the
// test finishes; running the server rewires it via logging.New and the
// OTel bootstrap. Tests using it must not run in parallel.
func saveSlogDefault(t *testing.T) {
	t.Helper()

	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })
}

// TestNewCommand_RunShouldBootstrapServerUntilContextCanceled boots the
// real server through the command's Run function; the pre-canceled context
// makes it start up fully and immediately shut down cleanly. If Bootstrap
// fails, Run exits the whole test process with status 1 — that is the
// command's intended failure behavior, so a failure here is loud rather
// than graceful.
func TestNewCommand_RunShouldBootstrapServerUntilContextCanceled(t *testing.T) {
	saveSlogDefault(t)
	t.Setenv("OTEL_LOGS_EXPORTER", "none")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	c := NewCommand()
	c.SetArgs([]string{"-c", writeServerTestConfig(t)})

	if err := c.ExecuteContext(ctx); err != nil {
		t.Fatalf("expected the command to run and shut down cleanly, got %v", err)
	}
}

// TestExecute_ShouldShutDownOnInterruptSignal exercises Command.Execute,
// which installs the process signal handler. The handler can only be
// installed once per process, so this must be the only test in the package
// that calls Execute.
func TestExecute_ShouldShutDownOnInterruptSignal(t *testing.T) {
	saveSlogDefault(t)
	t.Setenv("OTEL_LOGS_EXPORTER", "none")

	c := NewCommand()
	c.SetArgs([]string{"-c", writeServerTestConfig(t)})

	go func() {
		// Give Execute time to install the signal handler and start the
		// server; the signal shuts it down gracefully whenever it lands.
		time.Sleep(500 * time.Millisecond)
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}()

	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Execute()
	}()

	select {
	case <-done:
		// Execute returned without exiting the process: success.
	case <-time.After(30 * time.Second):
		t.Fatal("timed out waiting for Execute to shut down after SIGTERM")
	}
}

// TestNewCommand_SignShouldFailOnATakenHealthPortBeforeConnectingToNATS: the
// signer binds its health listener before it touches the broker. Bound
// later, a port conflict surfaced only after the signer had connected and
// logged its sign-queue subscription, which a supervisor (or the e2e
// harness) reads as started.
func TestNewCommand_SignShouldFailOnATakenHealthPortBeforeConnectingToNATS(t *testing.T) {
	saveSlogDefault(t)
	t.Setenv("OTEL_LOGS_EXPORTER", "none")

	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to take a port: %v", err)
	}
	defer taken.Close()

	// A port nothing listens on: reaching the broker step fails at once
	// with a NATS error instead of waiting for one.
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to pick a port: %v", err)
	}
	natsURL := "nats://" + closed.Addr().String()
	_ = closed.Close()

	c := NewCommand()
	c.SetArgs([]string{"-c", writeSignerTestConfig(t, taken.Addr().String(), natsURL), "sign"})

	err = c.ExecuteContext(context.Background())
	if err == nil || !strings.Contains(err.Error(), "health.listen") {
		t.Fatalf("expected the signer to stop on health.listen before the broker, got %v", err)
	}
}
