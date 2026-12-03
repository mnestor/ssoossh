package cmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mnestor/ssoossh/client/config"
	"github.com/mnestor/ssoossh/internal/api"
	"github.com/mnestor/ssoossh/internal/crypto/ssh/keypair"
)

// should parse and return a certificate from disk only if it is valid beyond
// the grace duration.
func TestReusableCertificateFile(t *testing.T) {
	t.Parallel()

	ca, err := keypair.NewEd25519KeyPair()
	if err != nil {
		t.Fatalf("NewEd25519KeyPair() error = %v", err)
	}
	caSigner, err := ssh.NewSignerFromKey(ca.Private())
	if err != nil {
		t.Fatalf("NewSignerFromKey() error = %v", err)
	}

	leaf, err := keypair.NewEd25519KeyPair()
	if err != nil {
		t.Fatalf("NewEd25519KeyPair() error = %v", err)
	}

	tests := []struct {
		name            string
		setupCert       func() string
		within          time.Duration
		shouldReturnNil bool
	}{
		{
			name: "should return a certificate valid beyond the grace period",
			setupCert: func() string {
				cert := &ssh.Certificate{
					Key:             leaf.Public(),
					CertType:        ssh.UserCert,
					ValidPrincipals: []string{"alice"},
					ValidAfter:      uint64(time.Now().Add(-time.Hour).Unix()),    //nolint:gosec
					ValidBefore:     uint64(time.Now().Add(2 * time.Hour).Unix()), //nolint:gosec
				}
				if err := cert.SignCert(rand.Reader, caSigner); err != nil {
					t.Fatalf("SignCert() error = %v", err)
				}
				certData := string(ssh.MarshalAuthorizedKey(cert))
				dir := t.TempDir()
				path := filepath.Join(dir, "cert")
				if err := os.WriteFile(path, []byte(certData), 0600); err != nil {
					t.Fatalf("write cert: %v", err)
				}
				return path
			},
			within:          1 * time.Minute,
			shouldReturnNil: false,
		},
		{
			name: "should return nil when certificate is expired",
			setupCert: func() string {
				cert := &ssh.Certificate{
					Key:             leaf.Public(),
					CertType:        ssh.UserCert,
					ValidPrincipals: []string{"alice"},
					ValidAfter:      uint64(time.Now().Add(-2 * time.Hour).Unix()), //nolint:gosec
					ValidBefore:     uint64(time.Now().Add(-time.Hour).Unix()),     //nolint:gosec
				}
				if err := cert.SignCert(rand.Reader, caSigner); err != nil {
					t.Fatalf("SignCert() error = %v", err)
				}
				certData := string(ssh.MarshalAuthorizedKey(cert))
				dir := t.TempDir()
				path := filepath.Join(dir, "cert")
				if err := os.WriteFile(path, []byte(certData), 0600); err != nil {
					t.Fatalf("write cert: %v", err)
				}
				return path
			},
			within:          1 * time.Minute,
			shouldReturnNil: true,
		},
		{
			name: "should return nil when certificate expires within the grace period",
			setupCert: func() string {
				cert := &ssh.Certificate{
					Key:             leaf.Public(),
					CertType:        ssh.UserCert,
					ValidPrincipals: []string{"alice"},
					ValidAfter:      uint64(time.Now().Add(-time.Hour).Unix()),       //nolint:gosec
					ValidBefore:     uint64(time.Now().Add(30 * time.Second).Unix()), //nolint:gosec
				}
				if err := cert.SignCert(rand.Reader, caSigner); err != nil {
					t.Fatalf("SignCert() error = %v", err)
				}
				certData := string(ssh.MarshalAuthorizedKey(cert))
				dir := t.TempDir()
				path := filepath.Join(dir, "cert")
				if err := os.WriteFile(path, []byte(certData), 0600); err != nil {
					t.Fatalf("write cert: %v", err)
				}
				return path
			},
			within:          1 * time.Minute,
			shouldReturnNil: true,
		},
		{
			name: "should return nil when the file does not exist",
			setupCert: func() string {
				return filepath.Join(t.TempDir(), "nonexistent")
			},
			within:          1 * time.Minute,
			shouldReturnNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := tt.setupCert()
			cert := reusableCertificateFile(path, tt.within)
			if tt.shouldReturnNil && cert != nil {
				t.Errorf("reusableCertificateFile() = %v, want nil", cert)
			}
			if !tt.shouldReturnNil && cert == nil {
				t.Errorf("reusableCertificateFile() = nil, want certificate")
			}
		})
	}
}

// should handle missing --code flag.
func TestServiceRetrieve_MissingCode(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	err := runServiceRetrieve(context.Background(), nil, &out, retrieveOptions{code: "", keyPath: "/tmp/key", grace: "1m"})
	if err == nil || !strings.Contains(err.Error(), "--code must not be empty") {
		t.Errorf("runServiceRetrieve() error = %v, want containing '--code must not be empty'", err)
	}
}

// should handle missing --key flag.
func TestServiceRetrieve_MissingKey(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	err := runServiceRetrieve(context.Background(), nil, &out, retrieveOptions{code: "code", keyPath: "", grace: "1m"})
	if err == nil || !strings.Contains(err.Error(), "--key must not be empty") {
		t.Errorf("runServiceRetrieve() error = %v, want containing '--key must not be empty'", err)
	}
}

// should reject an unusable --grace as a usage error that says what the
// flag takes.
func TestServiceRetrieve_InvalidGrace(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		grace string
		want  string
	}{
		{name: "should reject a value that is not a duration", grace: "invalid", want: `invalid value "invalid" for --grace: use a number with a unit, e.g. 30s, 5m or 1h`},
		{name: "should reject a number with no unit", grace: "5", want: `invalid value "5" for --grace: use a number with a unit, e.g. 30s, 5m or 1h`},
		{name: "should reject a negative duration", grace: "-1s", want: `invalid value "-1s" for --grace: it must not be negative`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			err := runServiceRetrieve(context.Background(), nil, &out, retrieveOptions{code: "code", keyPath: "/tmp/key", grace: tt.grace})
			var usage *usageError
			if !errors.As(err, &usage) || usage.Error() != tt.want {
				t.Errorf("got %v, want usage error %q", err, tt.want)
			}
		})
	}
}

// signedCertText returns a certificate in authorized_keys form, valid until
// validUntil. Shared by the outcome tests below, which care only about how
// much validity is left on whatever is already on disk.
func signedCertText(t *testing.T, validUntil time.Time) string {
	t.Helper()

	ca, err := keypair.NewEd25519KeyPair()
	if err != nil {
		t.Fatalf("NewEd25519KeyPair() error = %v", err)
	}
	caSigner, err := ssh.NewSignerFromKey(ca.Private())
	if err != nil {
		t.Fatalf("NewSignerFromKey() error = %v", err)
	}
	leaf, err := keypair.NewEd25519KeyPair()
	if err != nil {
		t.Fatalf("NewEd25519KeyPair() error = %v", err)
	}
	cert := &ssh.Certificate{
		Key:             leaf.Public(),
		CertType:        ssh.UserCert,
		ValidPrincipals: []string{"alice"},
		KeyId:           "svc",
		ValidAfter:      uint64(time.Now().Add(-time.Hour).Unix()), //nolint:gosec // a Unix timestamp is positive for any real date
		ValidBefore:     uint64(validUntil.Unix()),                 //nolint:gosec // a Unix timestamp is positive for any real date
	}
	if err := cert.SignCert(rand.Reader, caSigner); err != nil {
		t.Fatalf("SignCert() error = %v", err)
	}
	return string(ssh.MarshalAuthorizedKey(cert))
}

// retrieveFixture wires a RootCommand around a fakeAPIClient and returns the
// --key path to drive runServiceRetrieve with.
func retrieveFixture(t *testing.T, apiClient *fakeAPIClient) (*RootCommand, string) {
	t.Helper()
	return &RootCommand{cfg: &config.Config{Server: "https://example.test"}, api: apiClient},
		filepath.Join(t.TempDir(), "svc_key")
}

// The three outcomes runServiceRetrieve has to distinguish. Degraded is the
// one that matters most: from ssh_config's Match exec a non-zero exit blocks
// the connection, so a refresh failure must not take out access that a
// still-valid certificate on disk already covers.
func TestServiceRetrieve_ShouldSkipWhenTheCertificateIsValidBeyondGrace(t *testing.T) {
	t.Parallel()

	apiClient := &fakeAPIClient{}
	root, keyPath := retrieveFixture(t, apiClient)
	if err := os.WriteFile(certificatePathFor(keyPath), []byte(signedCertText(t, time.Now().Add(2*time.Hour))), 0600); err != nil {
		t.Fatalf("write cert: %v", err)
	}

	var out bytes.Buffer
	if err := runServiceRetrieve(context.Background(), root, &out, retrieveOptions{code: "code", keyPath: keyPath, grace: "1m"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if apiClient.retrieveCalled {
		t.Error("expected the server not to be contacted for a certificate valid beyond the grace window")
	}
}

// The skip is the usual outcome of a cron run, and cron mails whatever a job
// writes. Without --quiet the notice says when the certificate runs out; with
// it the skip writes nothing at all.
func TestServiceRetrieve_ShouldReportTheSkipOnlyWithoutQuiet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		quiet bool
		want  string
	}{
		{name: "the notice names the file and its expiry once", quiet: false, want: " is valid until "},
		{name: "quiet writes nothing", quiet: true, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			apiClient := &fakeAPIClient{}
			root, keyPath := retrieveFixture(t, apiClient)
			if err := os.WriteFile(certificatePathFor(keyPath), []byte(signedCertText(t, time.Now().Add(2*time.Hour))), 0600); err != nil {
				t.Fatalf("write cert: %v", err)
			}

			var out bytes.Buffer
			opts := retrieveOptions{code: "code", keyPath: keyPath, quiet: tt.quiet, grace: "1m"}
			if err := runServiceRetrieve(context.Background(), root, &out, opts); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if apiClient.retrieveCalled {
				t.Error("expected the server not to be contacted for a certificate valid beyond the grace window")
			}
			if tt.want == "" {
				if out.Len() != 0 {
					t.Errorf("expected no output with --quiet, got %q", out.String())
				}
				return
			}
			if !strings.Contains(out.String(), tt.want) {
				t.Errorf("notice %q does not contain %q", out.String(), tt.want)
			}
		})
	}
}

// A refresh that fails while the certificate still covers is the one sign
// that renewal is broken before access is lost, so --quiet leaves it alone.
func TestServiceRetrieve_ShouldKeepTheRefreshWarningWhenQuiet(t *testing.T) {
	t.Parallel()

	apiClient := &fakeAPIClient{retrieveErr: errors.New("server unreachable")}
	root, keyPath := retrieveFixture(t, apiClient)
	if err := os.WriteFile(certificatePathFor(keyPath), []byte(signedCertText(t, time.Now().Add(20*time.Minute))), 0600); err != nil {
		t.Fatalf("write cert: %v", err)
	}

	var out bytes.Buffer
	opts := retrieveOptions{code: "code", keyPath: keyPath, quiet: true, grace: "1h"}
	if err := runServiceRetrieve(context.Background(), root, &out, opts); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{"server unreachable", " is still valid until "} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("warning %q does not contain %q", out.String(), want)
		}
	}
}

func TestServiceRetrieve_ShouldRefreshWhenTheCertificateIsInsideGrace(t *testing.T) {
	t.Parallel()

	apiClient := &fakeAPIClient{retrieveCert: signedCertText(t, time.Now().Add(2*time.Hour))}
	root, keyPath := retrieveFixture(t, apiClient)
	if err := os.WriteFile(certificatePathFor(keyPath), []byte(signedCertText(t, time.Now().Add(30*time.Second))), 0600); err != nil {
		t.Fatalf("write cert: %v", err)
	}

	var out bytes.Buffer
	if err := runServiceRetrieve(context.Background(), root, &out, retrieveOptions{code: "code", keyPath: keyPath, grace: "1m"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !apiClient.retrieveCalled {
		t.Error("expected a certificate inside the grace window to be refreshed")
	}
}

func TestServiceRetrieve_ShouldRefreshWhenForced(t *testing.T) {
	t.Parallel()

	apiClient := &fakeAPIClient{retrieveCert: signedCertText(t, time.Now().Add(2*time.Hour))}
	root, keyPath := retrieveFixture(t, apiClient)
	if err := os.WriteFile(certificatePathFor(keyPath), []byte(signedCertText(t, time.Now().Add(2*time.Hour))), 0600); err != nil {
		t.Fatalf("write cert: %v", err)
	}

	var out bytes.Buffer
	if err := runServiceRetrieve(context.Background(), root, &out, retrieveOptions{code: "code", keyPath: keyPath, force: true, grace: "1m"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !apiClient.retrieveCalled {
		t.Error("expected --force to refresh a certificate that was still valid")
	}
}

func TestServiceRetrieve_ShouldSucceedWhenRefreshFailsButTheCertificateStillCovers(t *testing.T) {
	t.Parallel()

	apiClient := &fakeAPIClient{retrieveErr: errors.New("server unreachable")}
	root, keyPath := retrieveFixture(t, apiClient)
	certPath := certificatePathFor(keyPath)
	existing := signedCertText(t, time.Now().Add(20*time.Minute))
	if err := os.WriteFile(certPath, []byte(existing), 0600); err != nil {
		t.Fatalf("write cert: %v", err)
	}

	var out bytes.Buffer
	// --grace 1h forces a refresh attempt against a certificate with only
	// 20 minutes left, so the failure lands while the file is still good.
	if err := runServiceRetrieve(context.Background(), root, &out, retrieveOptions{code: "code", keyPath: keyPath, grace: "1h"}); err != nil {
		t.Fatalf("a failed refresh must not fail the command while the certificate is still valid, got: %v", err)
	}
	if !strings.Contains(out.String(), "server unreachable") {
		t.Errorf("warning %q does not name the refresh failure", out.String())
	}

	kept, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatalf("read cert: %v", err)
	}
	if string(kept) != existing {
		t.Error("expected the existing certificate to be left untouched by a failed refresh")
	}
}

func TestServiceRetrieve_ShouldFailWhenRefreshFailsAndTheCertificateIsExpired(t *testing.T) {
	t.Parallel()

	apiClient := &fakeAPIClient{retrieveErr: errors.New("server unreachable")}
	root, keyPath := retrieveFixture(t, apiClient)
	if err := os.WriteFile(certificatePathFor(keyPath), []byte(signedCertText(t, time.Now().Add(-time.Minute))), 0600); err != nil {
		t.Fatalf("write cert: %v", err)
	}

	var out bytes.Buffer
	err := runServiceRetrieve(context.Background(), root, &out, retrieveOptions{code: "code", keyPath: keyPath, grace: "1m"})
	if err == nil {
		t.Fatal("expected an expired certificate to leave a refresh failure fatal")
	}
}

func TestServiceRetrieve_ShouldFailWhenRefreshFailsAndThereIsNoCertificate(t *testing.T) {
	t.Parallel()

	apiClient := &fakeAPIClient{retrieveErr: errors.New("server unreachable")}
	root, keyPath := retrieveFixture(t, apiClient)

	var out bytes.Buffer
	err := runServiceRetrieve(context.Background(), root, &out, retrieveOptions{code: "code", keyPath: keyPath, grace: "1m"})
	if err == nil {
		t.Fatal("expected a refresh failure with nothing on disk to be fatal")
	}
}

func TestServiceRetrieve_ShouldWriteTheCertificateBesideTheKey(t *testing.T) {
	t.Parallel()

	fresh := signedCertText(t, time.Now().Add(2*time.Hour))
	apiClient := &fakeAPIClient{retrieveCert: fresh}
	root, keyPath := retrieveFixture(t, apiClient)

	var out bytes.Buffer
	if err := runServiceRetrieve(context.Background(), root, &out, retrieveOptions{code: "code", keyPath: keyPath, grace: "1m"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, err := os.ReadFile(certificatePathFor(keyPath))
	if err != nil {
		t.Fatalf("expected the certificate at the derived path: %v", err)
	}
	if string(got) != fresh {
		t.Error("expected the retrieved certificate to be written verbatim")
	}
}

// TestDescribeRetrieveError pins the message for each class of retrieval
// failure, so a server outage is no longer reported as an expired code.
func TestDescribeRetrieveError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "should report an expired code when the server answers 404",
			err:  &api.ResponseError{StatusCode: 404, Message: "unknown or expired enrollment code"},
			want: "enrollment code not found or expired; run 'ssoossh service enroll' to get a new one",
		},
		{
			name: "should report an expired code when the server answers 410",
			err:  &api.ResponseError{StatusCode: 410},
			want: "enrollment code not found or expired; run 'ssoossh service enroll' to get a new one",
		},
		{
			name: "should pass on the server's reason when it refuses the code",
			err:  &api.ResponseError{StatusCode: 403, Message: "source address not allowed"},
			want: "the server refused this enrollment code (status 403: source address not allowed)",
		},
		{
			name: "should say to retry later when the server rate limits",
			err:  &api.ResponseError{StatusCode: 429},
			want: "the server is rate limiting retrieval from this address; retry in a minute",
		},
		{
			name: "should blame the server, not the code, when the server fails",
			err:  &api.ResponseError{StatusCode: 500, Message: "signing timed out"},
			want: "the server failed to issue the certificate (status 500: signing timed out). This is a server problem, not your code; retry shortly or contact the ssoossh administrator",
		},
		{
			name: "should name the status for any other rejection",
			err:  &api.ResponseError{StatusCode: 400},
			want: "the server rejected the retrieval (status 400)",
		},
		{
			name: "should prefix a transport failure with the action",
			err:  errors.New("connection refused"),
			want: "retrieve certificate: connection refused",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := describeRetrieveError(tt.err).Error(); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// The server's response must stay reachable through the reworded error, so
// a caller can still branch on the status.
func TestDescribeRetrieveError_ShouldKeepTheResponseErrorUnwrappable(t *testing.T) {
	t.Parallel()

	respErr := &api.ResponseError{StatusCode: 500}
	if !errors.As(describeRetrieveError(respErr), &respErr) {
		t.Error("expected errors.As to find the *api.ResponseError")
	}
}
