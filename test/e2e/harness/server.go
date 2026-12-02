//go:build e2e || resilience || load

package harness

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// ServerOptions configures the ssoosshd instance StartServer launches. Zero
// values pick harness-appropriate defaults, not the product's own defaults —
// notably a much longer certificate lifetime than the shipped 30s, which
// would make the reuse assertion flaky and the ssh assertion a race.
type ServerOptions struct {
	// ValidDuration overrides the user certificate lifetime. Defaults to 8h.
	ValidDuration string
	// Extensions overrides the user certificate's permitted extensions.
	// Defaults to permit-pty and permit-agent-forwarding.
	Extensions []string
	// Args are inserted before --config on the ssoosshd command line, so a
	// test can select a startup mode ("serve", "api") - see split_test.go.
	Args []string
	// ExtraConfigYAML is appended verbatim to the rendered config. Used to
	// add top-level sections the template does not know about (pubsub for
	// the split-mode test). Not usable for cert_options.pam: that lives
	// under the cert_options key the template already renders, and a
	// duplicate top-level key is a YAML error — hence PAMRequireGroup below.
	ExtraConfigYAML string
	// AdminRequireGroup and AuditorGroup set admin.require_group and
	// admin.auditor_group. Both fail closed: with neither set,
	// config.AdminConfig.GrantsAuditor denies every caller, so a test that
	// logs in carrying an "auditor" group still gets refused. A test
	// exercising an admin or auditor surface has to name the groups here.
	AdminRequireGroup string
	AuditorGroup      string
	// SOCGroup sets admin.soc_group, the role between admin and auditor
	// (containment: disabling users, expiring enrollments). Empty leaves
	// SOC operations to admins only, the product default.
	SOCGroup string

	// UserRequireGroup sets cert_options.user.require to a group condition
	// ({group: <name>}), so only members may approve a user certificate.
	// Unset leaves the block out: any authenticated user may approve, the
	// product default (see CertOptionsUser.Require).
	UserRequireGroup string

	// ClientTimeout sets cert_options.client_timeout, the whole budget a
	// waiting client has before the server answers it. The approval window
	// is eight tenths of it (config.ApprovalTTLFor). It also sets
	// cert_options.console.client_timeout, which may not exceed it. Empty
	// keeps the product defaults (5m, 2m); an expiry test sets a few
	// seconds.
	ClientTimeout string

	// AdminDisableGracePeriod sets admin.disable_grace_period (e.g., "30m").
	// Empty uses the product default.
	AdminDisableGracePeriod string
	// AdminContactEmail sets admin.contact_email. Empty disables the display.
	AdminContactEmail string
	// AdminDisabledMessage sets admin.disabled_message. Empty disables the display.
	AdminDisabledMessage string

	// PAMRequireGroup sets cert_options.pam.require to a group condition
	// ({group: <name>}), restricting who may approve a PAM certificate.
	// Unset leaves the block out: no restriction, the product default (see
	// CertOptionsPAM.Require).
	PAMRequireGroup string
	// DSN points this server at a specific postgres database, so a test can
	// deliberately share one database across servers (multi-signer HA).
	// Empty means automatic: a private database per server when
	// SSOOSSH_E2E_POSTGRES_DSN is set, in-memory sqlite otherwise.
	DSN string
	// UserKeyIDTemplate sets cert_options.user.key_id_template. Empty keeps
	// the product default ({{.Username}}).
	UserKeyIDTemplate string
	// ExtraClaimFields sets authentication.fields.extra (template field
	// name -> claim name), for key ID template tests.
	ExtraClaimFields map[string]string

	// ServiceAccountsField sets authentication.fields.service_accounts, the
	// claim naming which service accounts an identity may approve service
	// certificates for. Empty leaves the key unset, which is the product
	// default and means no identity can approve a service enrollment --
	// so a service test has to set it.
	//
	// Rendered inside the fields block rather than appended through
	// ExtraConfigYAML: appending would need a second top-level
	// "authentication:" key, and the later one wins, silently discarding
	// client_id and provider_url.
	ServiceAccountsField string

	// FileDB keeps the sqlite database in a file under t.TempDir() instead
	// of in memory, so the test can open it beside the server
	// (Server.OpenDB) and seed rows no HTTP surface writes, such as the NSS
	// directory's stored entries. A postgres-backed run needs nothing extra:
	// its private database is already reachable.
	FileDB bool
}

// Server is a running ssoosshd subprocess.
type Server struct {
	// BaseURL is the origin ssoosshd is reachable at, also its
	// http.public_url.
	BaseURL string
	// CAPublicKey is the CA's public key in authorized_keys format, for
	// sshd's TrustedUserCAKeys (tier 3).
	CAPublicKey string
	// ClientID/ClientSecret are the OAuth credentials this instance is
	// configured with, for tests that need to drive the IdP directly.
	ClientID string

	// ConfigPath is the rendered config file, shared with the signer
	// process in split-mode tests - both halves must agree on the broker
	// and the CA key.
	ConfigPath string

	// db is where this instance keeps its data, for OpenDB.
	db dbTarget

	cmd            *exec.Cmd
	stdout, stderr *lockedBuffer
	name           string
}

// dbTarget is the database a rendered config points the server at: the
// provider and the connection string, exactly as written to db.*.
type dbTarget struct {
	provider string
	dsn      string
}

// The OAuth credentials every harness-rendered config carries; exposed on
// Server for tests that drive the IdP directly.
const (
	harnessClientID     = "e2e-test-client"
	harnessClientSecret = "e2e-test-secret"
)

// NewSignerConfig renders exactly the config StartServer would — fresh CA
// key, fresh (unused) port, same defaults and DSN resolution — and writes it
// without starting a process. For tests that run `ssoosshd sign` as a
// standalone signer with its own CA key (multi-signer split mode). Returns
// the config path and the CA public key in authorized_keys format.
func NewSignerConfig(t *testing.T, idp *IdentityProvider, opts ServerOptions) (configPath, caPublicKey string) {
	t.Helper()

	configPath, _, caPublicKey, _ = newServerConfig(t, idp, opts)
	return configPath, caPublicKey
}

// newServerConfig applies ServerOptions defaults, resolves the database,
// generates a CA key, renders the YAML, and writes it to a temp file. Both
// StartServer and NewSignerConfig build on it. db is the database the
// config names.
func newServerConfig(t *testing.T, idp *IdentityProvider, opts ServerOptions) (configPath, baseURL, caPublicKey string, db dbTarget) {
	t.Helper()

	if opts.ValidDuration == "" {
		opts.ValidDuration = "8h"
	}
	if len(opts.Extensions) == 0 {
		opts.Extensions = []string{"permit-pty", "permit-agent-forwarding"}
	}

	// Automatic database resolution: a private postgres database per server
	// when the environment advertises an instance, in-memory sqlite
	// otherwise. opts.DSN overrides both, for tests that deliberately share
	// one database across servers.
	dsn := opts.DSN
	if dsn == "" && os.Getenv("SSOOSSH_E2E_POSTGRES_DSN") != "" {
		dsn = NewPostgresDatabase(t)
	}
	db = dbTarget{provider: "postgres", dsn: dsn}
	if dsn == "" {
		db = dbTarget{provider: "sqlite", dsn: ":memory:"}
		if opts.FileDB {
			db.dsn = filepath.Join(t.TempDir(), "ssoosshd.db")
		}
	}

	port := freePort(t)
	baseURL = fmt.Sprintf("http://127.0.0.1:%d", port)
	// Every server gets its own health listener port: the default,
	// 127.0.0.1:8081, would let only one of the several processes a
	// multi-instance or split test starts come up.
	healthPort := freePort(t)

	sshKeyPEM, caPublicKey := generateCAKey(t)

	configYAML := renderServerConfig(serverConfigData{
		PublicURL:               baseURL,
		ServerName:              "127.0.0.1",
		Address:                 "127.0.0.1",
		Port:                    port,
		HealthPort:              healthPort,
		ClientID:                harnessClientID,
		ClientSecret:            harnessClientSecret,
		ProviderURL:             idp.URL(),
		SSHKeyPEM:               sshKeyPEM,
		ValidDuration:           opts.ValidDuration,
		Extensions:              opts.Extensions,
		AdminRequireGroup:       opts.AdminRequireGroup,
		AuditorGroup:            opts.AuditorGroup,
		SOCGroup:                opts.SOCGroup,
		UserRequireGroup:        opts.UserRequireGroup,
		ClientTimeout:           opts.ClientTimeout,
		AdminDisableGracePeriod: opts.AdminDisableGracePeriod,
		AdminContactEmail:       opts.AdminContactEmail,
		AdminDisabledMessage:    opts.AdminDisabledMessage,
		PAMRequireGroup:         opts.PAMRequireGroup,
		DB:                      db,
		UserKeyIDTemplate:       opts.UserKeyIDTemplate,
		ExtraClaimFields:        opts.ExtraClaimFields,
		ServiceAccountsField:    opts.ServiceAccountsField,
	}) + opts.ExtraConfigYAML

	configPath = filepath.Join(t.TempDir(), "ssoosshd.yaml")
	if err := os.WriteFile(configPath, []byte(configYAML), 0o600); err != nil {
		t.Fatalf("harness: failed to write server config: %v", err)
	}

	return configPath, baseURL, caPublicKey, db
}

// StartServer renders a config pointing at idp, starts ssoosshd against it,
// waits for /healthz, and registers teardown via t.Cleanup.
func StartServer(t *testing.T, idp *IdentityProvider, opts ServerOptions) *Server {
	t.Helper()

	configPath, baseURL, caPublicKey, db := newServerConfig(t, idp, opts)

	ssoosshdPath, _ := Binaries(t)

	args := append(append([]string{}, opts.Args...), "--config", configPath)
	cmd := exec.Command(ssoosshdPath, args...)
	var stdout, stderr lockedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("harness: failed to start ssoosshd: %v", err)
	}

	srv := &Server{
		ConfigPath:  configPath,
		BaseURL:     baseURL,
		CAPublicKey: caPublicKey,
		ClientID:    harnessClientID,
		db:          db,
		cmd:         cmd,
		stdout:      &stdout,
		stderr:      &stderr,
		name:        t.Name(),
	}

	t.Cleanup(func() { srv.shutdown(t) })

	srv.waitHealthy(t)

	return srv
}

// Logs returns everything ssoosshd has written to stdout and stderr so far.
// The harness config sends the log to stdout at DEBUG, so this is the
// process log a test can search for a record it expects, such as the
// access-log line for a refused request.
func (s *Server) Logs() string {
	return s.stdout.String() + s.stderr.String()
}

// waitHealthy polls /healthz until it answers or a deadline passes. Startup
// runs migrations, OIDC discovery against the harness IdP, and pub/sub
// bootstrap, so how long this takes isn't knowable in advance — hence
// polling rather than a fixed sleep.
func (s *Server) waitHealthy(t *testing.T) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		if s.cmd.ProcessState != nil {
			t.Fatalf("harness: ssoosshd exited before becoming healthy (%v)\nstderr:\n%s", s.cmd.ProcessState, s.stderr.String())
		}
		resp, err := http.Get(s.BaseURL + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
			lastErr = fmt.Errorf("unexpected status %d", resp.StatusCode)
		} else {
			lastErr = err
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("harness: ssoosshd did not become healthy before deadline: %v\nstderr:\n%s", lastErr, s.stderr.String())
}

// shutdown sends SIGTERM (matching production shutdown, which cancels the
// bootstrap context on that signal), falling back to Kill if it doesn't
// exit in time. On test failure it also writes captured logs to the
// artifacts directory.
func (s *Server) shutdown(t *testing.T) {
	t.Helper()

	if t.Failed() {
		// Keyed by port: a multi-instance test runs several servers under
		// one test name, and fixed filenames meant the last one to shut
		// down silently overwrote every other instance's diagnostics --
		// which is precisely the log you need when the instances disagree.
		port := s.BaseURL[strings.LastIndex(s.BaseURL, ":")+1:]
		writeArtifact(t, "ssoosshd-"+port+"-stdout.log", s.stdout.Bytes())
		writeArtifact(t, "ssoosshd-"+port+"-stderr.log", s.stderr.Bytes())
	}

	if s.cmd.Process == nil {
		return
	}

	// Drop this process's idle keep-alive connections before stopping the
	// server. Every harness HTTP client shares http.DefaultTransport, and
	// often (a quarter of the teardowns in one local tier 1 run) its pool
	// holds a connection to this server that never carried a request: the
	// transport dials when a request finds no idle connection, and if one
	// frees up before the dial finishes, the request takes that one and the
	// new connection is parked unused. ssoosshd never read a byte on it, so
	// net/http's Shutdown counts it as busy until it is five seconds old
	// (golang/go#22682) -- as long as ssoosshd's own shutdown bound and the
	// Kill fallback below. That wait was the bimodal 0.1s/5.1s test time in
	// #116. Closed here, the server reads EOF on it and stops at once.
	// DefaultClient has no Transport of its own, so this closes
	// DefaultTransport's pool.
	http.DefaultClient.CloseIdleConnections()

	done := make(chan error, 1)
	go func() { done <- s.cmd.Wait() }()

	_ = s.cmd.Process.Signal(syscall.SIGTERM) //nolint:errcheck // best-effort graceful shutdown; the Kill fallback below covers failure

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = s.cmd.Process.Kill() //nolint:errcheck // best-effort teardown
		<-done
	}
}

// claimedPorts records every port freePort has handed out in this process,
// so a port released back to the kernel cannot be handed to a second caller
// that has not bound it yet.
var claimedPorts sync.Map

// freePort binds an ephemeral TCP port, reads it, and closes the listener
// immediately so the subprocess that needs it (ssoosshd, sshd, a NATS
// container) can bind it instead.
//
// The close-then-rebind window is unavoidable here: these ports are handed
// to subprocesses and to container port mappings, neither of which can be
// passed an already-open listener. What is avoidable is handing the SAME
// port to two callers, which is the common case in practice -- the kernel
// will happily return a just-released port to the next :0 bind in the same
// process, and both callers then race to bind it. claimedPorts makes that
// impossible within a process; retries cover the case where the kernel
// keeps returning ports already spoken for.
//
// Across processes -- two e2e runs on one host -- the residual race remains
// and cannot be closed from here. It is now merely unlikely rather than
// certain, which is the point: nothing in the suite hardcodes a port any
// more (see StartNATS), so a collision needs the kernel to hand the same
// ephemeral port to two processes in the same instant. Concurrent e2e runs
// are still not supported; make test-e2e serialises them (Makefile). See
// docs/dev/e2e-testing-plan.md, "Ports".
func freePort(t *testing.T) int {
	t.Helper()

	const attempts = 20
	for range attempts {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("harness: failed to allocate a port: %v", err)
		}
		addr, ok := ln.Addr().(*net.TCPAddr)
		if !ok {
			_ = ln.Close()
			t.Fatalf("harness: expected a *net.TCPAddr from a tcp listener, got %T", ln.Addr())
		}
		port := addr.Port
		if err := ln.Close(); err != nil {
			t.Fatalf("harness: failed to release the probe listener: %v", err)
		}

		if _, taken := claimedPorts.LoadOrStore(port, struct{}{}); !taken {
			return port
		}
	}

	t.Fatalf("harness: could not find an unclaimed ephemeral port in %d attempts", attempts)
	return 0
}

// generateCAKey returns a fresh ed25519 CA keypair: the OpenSSH-PEM private
// key for ssh_key, and the public key in authorized_keys format for
// TrustedUserCAKeys.
func generateCAKey(t *testing.T) (privatePEM, publicAuthorizedKey string) {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("harness: failed to generate CA key: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "e2e-test-ca")
	if err != nil {
		t.Fatalf("harness: failed to marshal CA private key: %v", err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("harness: failed to derive CA public key: %v", err)
	}

	return string(pem.EncodeToMemory(block)), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
}

type serverConfigData struct {
	PublicURL               string
	ServerName              string
	Address                 string
	Port                    int
	HealthPort              int
	ClientID                string
	ClientSecret            string
	ProviderURL             string
	SSHKeyPEM               string
	ValidDuration           string
	Extensions              []string
	AdminRequireGroup       string
	AuditorGroup            string
	SOCGroup                string
	UserRequireGroup        string
	ClientTimeout           string
	AdminDisableGracePeriod string
	AdminContactEmail       string
	AdminDisabledMessage    string
	PAMRequireGroup         string
	DB                      dbTarget
	UserKeyIDTemplate       string
	ExtraClaimFields        map[string]string
	ServiceAccountsField    string
}

// renderServerConfig builds the ssoosshd config YAML from d directly (not
// from a text/template over hand-typed prose) — the exact obstacle
// docs/dev/e2e-testing-plan.md calls out: "authentication:" must be top-level,
// not nested under "http:", which the project's own sample once got wrong.
func renderServerConfig(d serverConfigData) string {
	var b strings.Builder

	fmt.Fprintf(&b, "http:\n")
	fmt.Fprintf(&b, "  public_url: %q\n", d.PublicURL)
	fmt.Fprintf(&b, "  server_name: %q\n", d.ServerName)
	fmt.Fprintf(&b, "  address: %q\n", d.Address)
	fmt.Fprintf(&b, "  port: %d\n", d.Port)

	fmt.Fprintf(&b, "authentication:\n")
	fmt.Fprintf(&b, "  client_id: %q\n", d.ClientID)
	fmt.Fprintf(&b, "  client_secret: %q\n", d.ClientSecret)
	fmt.Fprintf(&b, "  provider_url: %q\n", d.ProviderURL)
	fmt.Fprintf(&b, "  scopes: \"profile email\"\n")
	fmt.Fprintf(&b, "  fields:\n")
	fmt.Fprintf(&b, "    username: \"preferred_username\"\n")
	fmt.Fprintf(&b, "    groups: \"groups\"\n")
	fmt.Fprintf(&b, "    email: \"email\"\n")
	if d.ServiceAccountsField != "" {
		fmt.Fprintf(&b, "    service_accounts: %q\n", d.ServiceAccountsField)
	}
	if len(d.ExtraClaimFields) > 0 {
		fmt.Fprintf(&b, "    extra:\n")
		// Sorted so the rendered config is deterministic across runs.
		names := make([]string, 0, len(d.ExtraClaimFields))
		for name := range d.ExtraClaimFields {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			fmt.Fprintf(&b, "      %s: %q\n", name, d.ExtraClaimFields[name])
		}
	}

	// d.DB is throwaway sqlite (in memory, or in a temp file for a test
	// that seeds rows) or a postgres database this server owns outright:
	// newServerConfig provisions a private one per server via
	// NewPostgresDatabase (so runs with SSOOSSH_E2E_POSTGRES_DSN exercise
	// the same flows on real dialect semantics with sqlite-equivalent
	// isolation), or the test passed ServerOptions.DSN to deliberately share
	// one database across servers.
	fmt.Fprintf(&b, "db:\n")
	fmt.Fprintf(&b, "  provider: %s\n", d.DB.provider)
	fmt.Fprintf(&b, "  connection_string: %q\n", d.DB.dsn)

	fmt.Fprintf(&b, "health:\n")
	fmt.Fprintf(&b, "  listen: \"127.0.0.1:%d\"\n", d.HealthPort)

	fmt.Fprintf(&b, "production: false\n")
	fmt.Fprintf(&b, "logging:\n")
	fmt.Fprintf(&b, "  level: DEBUG\n")
	// Stdout too, or process logs land in a timberjack temp file where
	// neither artifact capture nor the signer-readiness poll can see them.
	fmt.Fprintf(&b, "  enable_stdout: true\n")

	fmt.Fprintf(&b, "ssh_key: |\n")
	for _, line := range strings.Split(strings.TrimRight(d.SSHKeyPEM, "\n"), "\n") {
		fmt.Fprintf(&b, "  %s\n", line)
	}

	fmt.Fprintf(&b, "cert_options:\n")
	if d.ClientTimeout != "" {
		fmt.Fprintf(&b, "  client_timeout: %q\n", d.ClientTimeout)
		// The console type carries its own budget (2m by default), and the
		// server refuses to start when it exceeds the global one, so a
		// shortened global shortens it too.
		fmt.Fprintf(&b, "  console:\n")
		fmt.Fprintf(&b, "    client_timeout: %q\n", d.ClientTimeout)
	}
	fmt.Fprintf(&b, "  user:\n")
	fmt.Fprintf(&b, "    valid_duration: %s\n", d.ValidDuration)
	if d.UserRequireGroup != "" {
		fmt.Fprintf(&b, "    require:\n")
		fmt.Fprintf(&b, "      group: %q\n", d.UserRequireGroup)
	}
	if d.UserKeyIDTemplate != "" {
		fmt.Fprintf(&b, "    key_id_template: %q\n", d.UserKeyIDTemplate)
	}
	fmt.Fprintf(&b, "    extensions:\n")
	for _, ext := range d.Extensions {
		fmt.Fprintf(&b, "      - %s\n", ext)
	}
	// The pam block's valid_duration and extensions keep the product
	// defaults (30s, none) — appropriate for a certificate validated once
	// in-process and discarded.
	if d.PAMRequireGroup != "" {
		fmt.Fprintf(&b, "  pam:\n")
		fmt.Fprintf(&b, "    require:\n")
		fmt.Fprintf(&b, "      group: %q\n", d.PAMRequireGroup)
	}

	renderAdminConfig(&b, d)

	return b.String()
}

// renderAdminConfig writes the admin block if any admin option is set.
func renderAdminConfig(b *strings.Builder, d serverConfigData) {
	// admin is a top-level key, so it closes the cert_options tree above.
	// Emitted when a test configures any admin option: leaving the block out
	// entirely is what the product default looks like, and writing empty
	// strings would instead assert that "" is a value.
	if d.AdminRequireGroup == "" && d.AuditorGroup == "" && d.SOCGroup == "" && d.AdminDisableGracePeriod == "" && d.AdminContactEmail == "" && d.AdminDisabledMessage == "" {
		return
	}

	fmt.Fprintf(b, "admin:\n")
	if d.AdminRequireGroup != "" {
		fmt.Fprintf(b, "  require_group: %q\n", d.AdminRequireGroup)
	}
	if d.AuditorGroup != "" {
		fmt.Fprintf(b, "  auditor_group: %q\n", d.AuditorGroup)
	}
	if d.SOCGroup != "" {
		fmt.Fprintf(b, "  soc_group: %q\n", d.SOCGroup)
	}
	if d.AdminDisableGracePeriod != "" {
		fmt.Fprintf(b, "  disable_grace_period: %q\n", d.AdminDisableGracePeriod)
	}
	if d.AdminContactEmail != "" {
		fmt.Fprintf(b, "  contact_email: %q\n", d.AdminContactEmail)
	}
	if d.AdminDisabledMessage != "" {
		fmt.Fprintf(b, "  disabled_message: %q\n", d.AdminDisabledMessage)
	}
}
