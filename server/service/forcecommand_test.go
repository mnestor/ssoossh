package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mnestor/ssoossh/internal/crypto/ssh/keypair"
	"github.com/mnestor/ssoossh/server/config"
	"github.com/mnestor/ssoossh/server/model"
	"github.com/mnestor/ssoossh/server/utils/errorresponses"
)

// testForceCommand carries the characters a command most often needs and a
// careless encoder most often mangles: quotes, a variable and spaces.
const testForceCommand = `/usr/local/bin/backup --nightly "$SSH_ORIGINAL_COMMAND"`

func TestNarrowRequestedOptions_ShouldKeepForceCommandOnlyForService(t *testing.T) {
	t.Parallel()

	policies := mustCertTypePolicies(t, config.CertificateOptions{})

	tests := []struct {
		name     string
		certType model.CertificateType
		want     string
	}{
		{name: "should keep it for service", certType: model.CertificateTypeService, want: testForceCommand},
		{name: "should drop it for user", certType: model.CertificateTypeUser, want: ""},
		{name: "should drop it for PAM", certType: model.CertificateTypePAM, want: ""},
		{name: "should drop it for console", certType: model.CertificateTypeConsole, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			narrowed := narrowRequestedOptions(policies[tt.certType], RequestedOptions{ForceCommand: testForceCommand})
			if narrowed.ForceCommand != tt.want {
				t.Errorf("got ForceCommand %q, want %q", narrowed.ForceCommand, tt.want)
			}
		})
	}
}

// Dropping a requested command would issue a wider certificate than the
// caller asked for, so a type that never issues one refuses the request.
func TestCreateRequest_ShouldRefuseAForceCommandItCannotIssue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		certType model.CertificateType
		cmd      string
		wantErr  string
	}{
		{name: "should refuse it on a user request", certType: model.CertificateTypeUser, cmd: testForceCommand, wantErr: "only on service certificates"},
		{name: "should refuse it on a PAM request", certType: model.CertificateTypePAM, cmd: testForceCommand, wantErr: "only on service certificates"},
		{name: "should refuse it on a console request", certType: model.CertificateTypeConsole, cmd: testForceCommand, wantErr: "only on service certificates"},
		{name: "should refuse a malformed one on a service request", certType: model.CertificateTypeService, cmd: "/bin/true\n/bin/false", wantErr: "control character"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc := newTestCertRequestServiceWithOptions(t, config.CertificateOptions{})
			_, err := svc.CreateRequest(context.Background(), NewCertRequestParams{
				Type:             tt.certType,
				PublicKey:        "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestKey test@host",
				Username:         "root",
				Hostname:         "web01",
				SourceIP:         "203.0.113.9",
				RequestedOptions: RequestedOptions{ForceCommand: tt.cmd},
			})
			var invalid *errorresponses.InvalidRequestError
			if !errors.As(err, &invalid) || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("got error %v, want an InvalidRequestError containing %q", err, tt.wantErr)
			}
			if n := countCertRequests(t, svc.db); n != 0 {
				t.Errorf("stored %d requests, want none", n)
			}
		})
	}
}

// The command the enroller sent is the command every certificate of the
// enrollment carries, byte for byte, through approval, storage and the
// signer.
func TestEnrollmentRetrieve_ShouldIssueTheRequestedForceCommand(t *testing.T) {
	t.Parallel()

	svc := newTestCertRequestServiceWithOptions(t, config.CertificateOptions{
		Service: config.CertOptionsService{
			ValidDuration:      time.Hour,
			EnrollmentDuration: 24 * time.Hour,
		},
		ClientTimeout: 50 * time.Second,
	})
	enrollment := newTestEnrollmentService(t, svc)
	startTestPipeline(t, svc)

	clientKeypair, err := keypair.NewEd25519KeyPair()
	if err != nil {
		t.Fatalf("failed to generate client keypair: %v", err)
	}
	clientPub, err := clientKeypair.MarshalAuthorizedKey()
	if err != nil {
		t.Fatalf("failed to marshal client public key: %v", err)
	}
	requestID, err := svc.createRequestID(context.Background(), NewCertRequestParams{
		Type:             model.CertificateTypeService,
		PublicKey:        clientPub,
		SourceIP:         "203.0.113.9",
		RequestedOptions: RequestedOptions{ForceCommand: testForceCommand},
	})
	if err != nil {
		t.Fatalf("unexpected error creating service request: %v", err)
	}
	seedUser(t, svc.db, "sub-svc")
	if err := svc.Approve(context.Background(), requestID,
		&Identity{Username: "approver", Subject: "sub-svc", ServiceAccounts: []string{"svc-backup"}},
		DecisionContext{}, ApprovalSelection{ServiceAccount: "svc-backup"}); err != nil {
		t.Fatalf("unexpected error approving service request: %v", err)
	}

	var row model.Enrollment
	if err := svc.db.First(&row).Error; err != nil {
		t.Fatalf("expected an enrollment row, got error: %v", err)
	}
	var stored RequestedOptions
	if err := json.Unmarshal([]byte(row.OptionSet), &stored); err != nil {
		t.Fatalf("failed to decode option set: %v", err)
	}
	if stored.ForceCommand != testForceCommand {
		t.Errorf("enrollment stores ForceCommand %q, want %q", stored.ForceCommand, testForceCommand)
	}

	certText, err := enrollment.Retrieve(context.Background(), row.Code, "203.0.113.9")
	if err != nil {
		t.Fatalf("Retrieve() error = %v, want a certificate", err)
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(certText))
	if err != nil {
		t.Fatalf("failed to parse the retrieved certificate: %v", err)
	}
	cert, ok := pub.(*ssh.Certificate)
	if !ok {
		t.Fatalf("retrieved key is %T, want *ssh.Certificate", pub)
	}
	if got := cert.CriticalOptions["force-command"]; got != testForceCommand {
		t.Errorf("certificate force-command = %q, want %q", got, testForceCommand)
	}
}
