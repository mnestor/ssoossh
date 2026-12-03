package service

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/mnestor/ssoossh/server/config"
	"github.com/mnestor/ssoossh/server/model"
)

// storedOptions creates a user request with opts seen from sourceIP and
// returns the requested options as persisted.
func storedOptions(t *testing.T, sourceIP string, opts RequestedOptions) RequestedOptions {
	t.Helper()

	svc := newTestCertRequestService(t, 0)
	requestID, err := svc.createRequestID(context.Background(), NewCertRequestParams{
		Type:             model.CertificateTypeUser,
		PublicKey:        "ssh-ed25519 AAAA...",
		SourceIP:         sourceIP,
		RequestedOptions: opts,
	})
	if err != nil {
		t.Fatalf("unexpected error creating request: %v", err)
	}
	var req model.CertificateRequest
	if err := svc.db.First(&req, "id = ?", requestID).Error; err != nil {
		t.Fatalf("unexpected error reading back the request: %v", err)
	}
	var stored RequestedOptions
	if err := json.Unmarshal([]byte(req.RequestedOptions), &stored); err != nil {
		t.Fatalf("failed to decode persisted requested options: %v", err)
	}
	return stored
}

// The temporary list is client input like the stable one, so it is cleaned
// on the way in the same way, and an address is never in both lists.
func TestCreateRequest_ShouldNormalizeTemporarySourceAddresses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		sourceIP      string
		stable        []string
		temporary     []string
		wantStable    []string
		wantTemporary []string
	}{
		{
			name:          "should store temporary addresses apart from stable ones",
			sourceIP:      "203.0.113.9",
			stable:        []string{"2001:db8::5/64"},
			temporary:     []string{"2001:db8::a1b2/64"},
			wantStable:    []string{"2001:db8::5/64", "203.0.113.9"},
			wantTemporary: []string{"2001:db8::a1b2/64"},
		},
		{
			name:          "should drop link-local addresses and repeats, and canonicalize",
			sourceIP:      "203.0.113.9",
			temporary:     []string{"fe80::1/64", "2001:DB8::A1B2/64", "2001:db8::a1b2/64"},
			wantStable:    []string{"203.0.113.9"},
			wantTemporary: []string{"2001:db8::a1b2/64"},
		},
		{
			name:          "should keep an address reported both ways only as stable",
			sourceIP:      "203.0.113.9",
			stable:        []string{"2001:db8::5/64"},
			temporary:     []string{"2001:db8::5/64", "2001:db8::a1b2/64"},
			wantStable:    []string{"2001:db8::5/64", "203.0.113.9"},
			wantTemporary: []string{"2001:db8::a1b2/64"},
		},
		// A privacy host sends from its temporary address, so that is what
		// ssoosshd usually observes. Folding it into the stable list would
		// lose the one fact the approval page needs about it.
		{
			name:          "should not fold an observed temporary address into the stable list",
			sourceIP:      "2001:db8::a1b2",
			stable:        []string{"2001:db8::5/64"},
			temporary:     []string{"2001:db8::a1b2/64"},
			wantStable:    []string{"2001:db8::5/64"},
			wantTemporary: []string{"2001:db8::a1b2/64"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := storedOptions(t, tt.sourceIP, RequestedOptions{SourceAddresses: tt.stable, TemporarySourceAddresses: tt.temporary})
			if !slices.Equal(got.SourceAddresses, tt.wantStable) {
				t.Errorf("SourceAddresses = %v, want %v", got.SourceAddresses, tt.wantStable)
			}
			if !slices.Equal(got.TemporarySourceAddresses, tt.wantTemporary) {
				t.Errorf("TemporarySourceAddresses = %v, want %v", got.TemporarySourceAddresses, tt.wantTemporary)
			}
		})
	}
}

// A temporary address is a candidate like any other: the approver can pin
// it, and its link anchors "Use the whole subnet", which is the fix for a
// host that sends from rotating addresses.
func TestApprove_ShouldAnchorAPinToATemporaryAddress(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		selection []string
		want      []string
	}{
		{name: "should pin the temporary address itself", selection: []string{"2001:db8::a1b2/128"}, want: []string{"2001:db8::a1b2/128"}},
		{name: "should pin the subnet around it", selection: []string{"2001:db8::/64"}, want: []string{"2001:db8::/64"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc := newTestCertRequestServiceWithOptions(t, config.CertificateOptions{
				Service: config.CertOptionsService{
					ValidDuration:      time.Hour,
					EnrollmentDuration: 24 * time.Hour,
					SourceAddress:      config.SourceAddressOptions{Pin: sourceAddressTestAxis(config.SourceAddressModeOptional)},
				},
			})
			requestID, err := svc.createRequestID(context.Background(), NewCertRequestParams{
				Type:      model.CertificateTypeService,
				PublicKey: "ssh-ed25519 AAAA...",
				SourceIP:  "203.0.113.9",
				RequestedOptions: RequestedOptions{
					TemporarySourceAddresses: []string{"2001:db8::a1b2/64"},
				},
			})
			if err != nil {
				t.Fatalf("unexpected error creating request: %v", err)
			}
			identity := &Identity{Username: "alice", Subject: "sub-1", ServiceAccounts: []string{"svc-alice"}}
			seedUser(t, svc.db, identity.Subject)
			if err := svc.Approve(context.Background(), requestID, identity, DecisionContext{},
				ApprovalSelection{ServiceAccount: "svc-alice", SourceAddressPin: tt.selection}); err != nil {
				t.Fatalf("unexpected error approving: %v", err)
			}
			var enrollment model.Enrollment
			if err := svc.db.First(&enrollment, "certificate_request_id = ?", requestID).Error; err != nil {
				t.Fatalf("unexpected error reading back the enrollment: %v", err)
			}
			if got := enrollmentPin(t, enrollment); !slices.Equal(got, tt.want) {
				t.Errorf("got pin %v, want %v", got, tt.want)
			}
		})
	}
}

// What the host reported is a request for nothing; like SourceAddresses,
// the temporary list never reaches the granted options.
func TestNarrowRequestedOptions_ShouldDropTemporarySourceAddresses(t *testing.T) {
	t.Parallel()

	policies := mustCertTypePolicies(t, config.CertificateOptions{})
	narrowed := narrowRequestedOptions(policies[model.CertificateTypeService], RequestedOptions{
		TemporarySourceAddresses: []string{"2001:db8::a1b2/64"},
	})
	if narrowed.TemporarySourceAddresses != nil {
		t.Errorf("granted TemporarySourceAddresses = %v, want none", narrowed.TemporarySourceAddresses)
	}
}
