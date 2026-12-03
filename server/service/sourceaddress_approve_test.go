package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mnestor/ssoossh/server/config"
	"github.com/mnestor/ssoossh/server/model"
	"github.com/mnestor/ssoossh/server/utils/errorresponses"
)

// sourceAddressTestAxis is an enabled axis at the default ceilings.
func sourceAddressTestAxis(mode string) config.SourceAddressAxis {
	return config.SourceAddressAxis{
		Mode:          mode,
		MaxExpansion:  config.SourceAddressExpansion{IPv4: 24, IPv6: 64},
		DefaultPrefix: config.SourceAddressPrefix{IPv4: 32, IPv6: 128},
		MaxEntries:    8,
	}
}

// approveServiceWithSelection creates a service request from a host that
// reports 10.1.1.5/24 and is seen at 203.0.113.9, approves it with
// selection under opts, and returns the approval error and the stored
// enrollment (zero when the approval failed).
func approveServiceWithSelection(t *testing.T, sa config.SourceAddressOptions, selection ApprovalSelection) (model.Enrollment, error) {
	t.Helper()

	svc := newTestCertRequestServiceWithOptions(t, config.CertificateOptions{
		Service: config.CertOptionsService{
			ValidDuration:      time.Hour,
			EnrollmentDuration: 24 * time.Hour,
			SourceAddress:      sa,
		},
	})
	requestID, err := svc.createRequestID(context.Background(), NewCertRequestParams{
		Type:      model.CertificateTypeService,
		PublicKey: "ssh-ed25519 AAAA...",
		SourceIP:  "203.0.113.9",
		RequestedOptions: RequestedOptions{
			SourceAddresses: []string{"10.1.1.5/24"},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error creating request: %v", err)
	}

	identity := &Identity{Username: "alice", Subject: "sub-1", ServiceAccounts: []string{"svc-alice"}}
	seedUser(t, svc.db, identity.Subject)
	selection.ServiceAccount = "svc-alice"
	if err := svc.Approve(context.Background(), requestID, identity, DecisionContext{}, selection); err != nil {
		return model.Enrollment{}, err
	}

	var enrollment model.Enrollment
	if err := svc.db.First(&enrollment, "certificate_request_id = ?", requestID).Error; err != nil {
		t.Fatalf("unexpected error reading back the enrollment: %v", err)
	}
	return enrollment, nil
}

// enrollmentPin decodes the source-address option an enrollment's
// certificates will carry.
func enrollmentPin(t *testing.T, e model.Enrollment) []string {
	t.Helper()
	var opts RequestedOptions
	if err := json.Unmarshal([]byte(e.OptionSet), &opts); err != nil {
		t.Fatalf("failed to decode option set: %v", err)
	}
	return opts.SourceAddresses
}

// TestCertRequestService_Approve_ShouldApplyTheSourceAddressPin covers the
// pin axis end to end through approval: what the approver chose is what the
// enrollment's option set carries, bounded by config.
func TestCertRequestService_Approve_ShouldApplyTheSourceAddressPin(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		mode      string
		selection []string
		want      []string
		wantErr   string
	}{
		{name: "should store the approver's pin", mode: config.SourceAddressModeOptional, selection: []string{"10.1.1.0/24"}, want: []string{"10.1.1.0/24"}},
		{name: "should store a mix of reported and observed networks", mode: config.SourceAddressModeOptional, selection: []string{"203.0.113.9/32", "10.1.1.5/32"}, want: []string{"10.1.1.5/32", "203.0.113.9/32"}},
		{name: "should store no pin when an optional pin is left empty", mode: config.SourceAddressModeOptional, selection: nil, want: nil},
		{name: "should discard a pin sent while the axis is disabled", mode: config.SourceAddressModeDisabled, selection: []string{"10.1.1.0/24"}, want: nil},
		{name: "should refuse an empty pin when required", mode: config.SourceAddressModeRequired, selection: nil, wantErr: "at least one source-address pin network"},
		{name: "should refuse a network the request did not carry", mode: config.SourceAddressModeOptional, selection: []string{"10.9.9.0/24"}, wantErr: "contains none of the addresses"},
		{name: "should refuse a network wider than the ceiling", mode: config.SourceAddressModeOptional, selection: []string{"10.1.0.0/16"}, wantErr: "wider than the /24"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e, err := approveServiceWithSelection(t, config.SourceAddressOptions{Pin: sourceAddressTestAxis(tt.mode)}, ApprovalSelection{SourceAddressPin: tt.selection})
			if tt.wantErr != "" {
				var invalid *errorresponses.InvalidRequestError
				if !errors.As(err, &invalid) || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("got error %v, want an InvalidRequestError containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error approving: %v", err)
			}
			if got := enrollmentPin(t, e); !slices.Equal(got, tt.want) {
				t.Errorf("got pin %v, want %v", got, tt.want)
			}
		})
	}
}

// TestCertRequestService_Approve_ShouldNotPinFromTheRetrievalSelection
// guards the axes against crossing: a retrieval selection must never reach
// the certificate.
func TestCertRequestService_Approve_ShouldNotPinFromTheRetrievalSelection(t *testing.T) {
	t.Parallel()

	e, err := approveServiceWithSelection(t, config.SourceAddressOptions{
		Pin:       sourceAddressTestAxis(config.SourceAddressModeOptional),
		Retrieval: config.SourceAddressRetrieval{SourceAddressAxis: sourceAddressTestAxis(config.SourceAddressModeOptional)},
	}, ApprovalSelection{RetrievalNetworks: []string{"203.0.113.0/24"}})
	if err != nil {
		t.Fatalf("unexpected error approving: %v", err)
	}
	if got := enrollmentPin(t, e); got != nil {
		t.Errorf("got pin %v, want none", got)
	}
}

// TestCertRequestService_Detail_ShouldDescribeTheSourceAddressPolicy covers
// what the approval page is told: the service type gets both axes, with a
// disabled axis reduced to its mode, and other types get nothing.
func TestCertRequestService_Detail_ShouldDescribeTheSourceAddressPolicy(t *testing.T) {
	t.Parallel()

	pin := sourceAddressTestAxis(config.SourceAddressModeRequired)
	pin.AllowedNetworks = []string{"10.0.0.0/8"}
	svc := newTestCertRequestServiceWithOptions(t, config.CertificateOptions{
		User: config.CertOptionsUser{ValidDuration: time.Hour},
		Service: config.CertOptionsService{
			ValidDuration:      time.Hour,
			EnrollmentDuration: 24 * time.Hour,
			SourceAddress:      config.SourceAddressOptions{Pin: pin},
		},
	})
	identity := &Identity{Username: "alice", Subject: "sub-1"}
	seedUser(t, svc.db, identity.Subject)

	detailFor := func(typ model.CertificateType) *RequestDetail {
		t.Helper()
		id, err := svc.createRequestID(context.Background(), NewCertRequestParams{Type: typ, PublicKey: "ssh-ed25519 AAAA...", SourceIP: "203.0.113.9"})
		if err != nil {
			t.Fatalf("unexpected error creating request: %v", err)
		}
		d, err := svc.Detail(context.Background(), id, identity)
		if err != nil {
			t.Fatalf("unexpected error reading detail: %v", err)
		}
		return d
	}

	t.Run("should describe both axes for a service request", func(t *testing.T) {
		got := detailFor(model.CertificateTypeService).SourceAddressPolicy
		want := &SourceAddressPolicy{
			Pin:       SourceAddressAxisSettings{Mode: "required", MaxExpansionIPv4: 24, MaxExpansionIPv6: 64, DefaultPrefixIPv4: 32, DefaultPrefixIPv6: 128, AllowedNetworks: []string{"10.0.0.0/8"}, MaxEntries: 8},
			Retrieval: SourceAddressAxisSettings{Mode: "disabled"},
		}
		if got == nil || got.Pin.Mode != want.Pin.Mode || got.Pin.MaxExpansionIPv4 != 24 || got.Pin.MaxExpansionIPv6 != 64 ||
			got.Pin.DefaultPrefixIPv4 != 32 || got.Pin.DefaultPrefixIPv6 != 128 ||
			!slices.Equal(got.Pin.AllowedNetworks, want.Pin.AllowedNetworks) || got.Pin.MaxEntries != 8 || got.Retrieval.Mode != "disabled" {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("should describe nothing for a user request", func(t *testing.T) {
		if got := detailFor(model.CertificateTypeUser).SourceAddressPolicy; got != nil {
			t.Errorf("got %+v, want nil", got)
		}
	})
}
