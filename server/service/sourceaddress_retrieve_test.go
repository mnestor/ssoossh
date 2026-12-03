package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mnestor/ssoossh/internal/crypto/ssh/keypair"
	"github.com/mnestor/ssoossh/server/config"
	"github.com/mnestor/ssoossh/server/model"
	"github.com/mnestor/ssoossh/server/notify"
	"github.com/mnestor/ssoossh/server/utils/errorresponses"
)

// TestRetrievalLockPermits is the specification for the check Retrieve runs
// against an enrollment's stored lock.
func TestRetrievalLockPermits(t *testing.T) {
	t.Parallel()

	lock := func(s string) *string { return &s }
	tests := []struct {
		name    string
		stored  *string
		ip      string
		want    bool
		wantErr bool
	}{
		{name: "should permit anything with no lock", stored: nil, ip: "198.51.100.7", want: true},
		{name: "should permit anything with an empty lock", stored: lock(""), ip: "198.51.100.7", want: true},
		{name: "should permit anything with an empty array", stored: lock("[]"), ip: "198.51.100.7", want: true},
		{name: "should permit an address inside the lock", stored: lock(`["203.0.113.0/24"]`), ip: "203.0.113.9", want: true},
		{name: "should permit an address inside any network of the lock", stored: lock(`["10.0.0.0/24","203.0.113.9/32"]`), ip: "203.0.113.9", want: true},
		{name: "should permit an IPv4-mapped address inside the lock", stored: lock(`["203.0.113.0/24"]`), ip: "::ffff:203.0.113.9", want: true},
		{name: "should refuse an address outside the lock", stored: lock(`["203.0.113.0/24"]`), ip: "198.51.100.7", want: false},
		{name: "should refuse an address that does not parse", stored: lock(`["203.0.113.0/24"]`), ip: "", want: false},
		{name: "should refuse everything when the lock does not decode", stored: lock(`not json`), ip: "203.0.113.9", want: false, wantErr: true},
		{name: "should refuse everything when a network does not parse", stored: lock(`["bad"]`), ip: "203.0.113.9", want: false, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := retrievalLockPermits(tt.stored, tt.ip)
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("got (%v, %v), want (%v, error %v)", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

// lockedEnrollmentFixture approves a real service enrollment locked to
// 203.0.113.0/24 through the approval path, with the signer running, and
// returns the retrieval service, its capturing notifier and the code.
func lockedEnrollmentFixture(t *testing.T, cooldown time.Duration) (*CertRequestService, *EnrollmentService, *capturingNotifier, string) {
	t.Helper()

	svc := newTestCertRequestServiceWithOptions(t, config.CertificateOptions{
		Service: config.CertOptionsService{
			ValidDuration:      time.Hour,
			EnrollmentDuration: 24 * time.Hour,
			SourceAddress: config.SourceAddressOptions{
				Retrieval: config.SourceAddressRetrieval{
					SourceAddressAxis: sourceAddressTestAxis(config.SourceAddressModeRequired),
					NotifyOnRefused:   true,
					NotifyCooldown:    cooldown,
				},
			},
		},
		ClientTimeout: 50 * time.Second, // signing grace = 5s
	})
	enrollment := newTestEnrollmentService(t, svc)
	notifier := &capturingNotifier{}
	enrollment.SetNotifier(notifier)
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
		Type:      model.CertificateTypeService,
		PublicKey: clientPub,
		SourceIP:  "203.0.113.9",
	})
	if err != nil {
		t.Fatalf("unexpected error creating service request: %v", err)
	}
	seedUser(t, svc.db, "sub-svc")
	if err := svc.Approve(context.Background(), requestID,
		&Identity{Username: "approver", Subject: "sub-svc", ServiceAccounts: []string{"svc-deploy"}},
		DecisionContext{}, ApprovalSelection{ServiceAccount: "svc-deploy", RetrievalNetworks: []string{"203.0.113.0/24"}}); err != nil {
		t.Fatalf("unexpected error approving service request: %v", err)
	}

	var row model.Enrollment
	if err := svc.db.First(&row).Error; err != nil {
		t.Fatalf("expected an enrollment row, got error: %v", err)
	}
	if row.RetrievalNetworks == nil || *row.RetrievalNetworks != `["203.0.113.0/24"]` {
		t.Fatalf("got stored lock %v, want [\"203.0.113.0/24\"]", row.RetrievalNetworks)
	}
	return svc, enrollment, notifier, row.Code
}

// TestEnrollmentRetrieve_ShouldRedeemFromInsideTheRetrievalLock covers the
// permitted side: a certificate, and a row that says so.
func TestEnrollmentRetrieve_ShouldRedeemFromInsideTheRetrievalLock(t *testing.T) {
	t.Parallel()

	svc, enrollment, notifier, code := lockedEnrollmentFixture(t, time.Hour)

	if _, err := enrollment.Retrieve(context.Background(), code, "203.0.113.50"); err != nil {
		t.Fatalf("Retrieve() error = %v, want a certificate", err)
	}

	var retrieval model.EnrollmentRetrieval
	if err := svc.db.First(&retrieval).Error; err != nil {
		t.Fatalf("failed to read the retrieval row: %v", err)
	}
	if !retrieval.Succeeded || retrieval.Outcome == nil || *retrieval.Outcome != model.RetrievalOutcomeSucceeded {
		t.Errorf("got succeeded %v outcome %v, want a succeeded row", retrieval.Succeeded, retrieval.Outcome)
	}
	for _, e := range notifier.captured() {
		if e.Kind == notify.KindServiceEnrollmentSourceRefused {
			t.Errorf("published a refusal for a permitted retrieval: %+v", e)
		}
	}
}

// TestEnrollmentRetrieve_ShouldRefuseFromOutsideTheRetrievalLock covers the
// refused side end to end: the caller is told the code does not exist, the
// attempt is recorded with no serial, no certificate is signed, and the
// owners hear about it once per cooldown.
func TestEnrollmentRetrieve_ShouldRefuseFromOutsideTheRetrievalLock(t *testing.T) {
	t.Parallel()

	svc, enrollment, notifier, code := lockedEnrollmentFixture(t, time.Hour)

	for range 2 {
		_, err := enrollment.Retrieve(context.Background(), code, "198.51.100.7")
		var notFound *errorresponses.NotFoundError
		if !errors.As(err, &notFound) {
			t.Fatalf("got error %v, want the NotFoundError an unknown code gets", err)
		}
	}

	var retrievals []model.EnrollmentRetrieval
	if err := svc.db.Find(&retrievals).Error; err != nil {
		t.Fatalf("failed to list retrievals: %v", err)
	}
	if len(retrievals) != 2 {
		t.Fatalf("got %d retrieval rows, want one per refused attempt", len(retrievals))
	}
	for _, r := range retrievals {
		if r.Succeeded || r.CertificateSerial != 0 || r.SourceIP != "198.51.100.7" ||
			r.Outcome == nil || *r.Outcome != model.RetrievalOutcomeRefusedSource {
			t.Errorf("got row %+v, want a refused_source row with serial 0 from 198.51.100.7", r)
		}
	}

	var certificates int64
	if err := svc.db.Model(&model.Certificate{}).Count(&certificates).Error; err != nil {
		t.Fatalf("failed to count certificates: %v", err)
	}
	if certificates != 0 {
		t.Errorf("got %d certificates, want none for a refused retrieval", certificates)
	}

	var refusals []capturedNotification
	for _, e := range notifier.captured() {
		if e.Kind == notify.KindServiceEnrollmentSourceRefused {
			refusals = append(refusals, e)
		}
	}
	if len(refusals) != 1 {
		t.Fatalf("got %d refusal notifications, want one inside the cooldown", len(refusals))
	}
	payload, ok := refusals[0].Payload.(*notify.ServiceEnrollmentSourceRefused)
	if !ok || payload.SourceIP != "198.51.100.7" || len(payload.AllowedNetworks) != 1 || payload.AllowedNetworks[0] != "203.0.113.0/24" {
		t.Errorf("got payload %+v, want the refused address and the lock", refusals[0].Payload)
	}
}

// TestEnrollmentRetrieve_ShouldMailEveryRefusalWithAZeroCooldown covers the
// documented meaning of a zero cooldown.
func TestEnrollmentRetrieve_ShouldMailEveryRefusalWithAZeroCooldown(t *testing.T) {
	t.Parallel()

	_, enrollment, notifier, code := lockedEnrollmentFixture(t, 0)

	for range 2 {
		if _, err := enrollment.Retrieve(context.Background(), code, "198.51.100.7"); err == nil {
			t.Fatal("Retrieve() accepted a refused address")
		}
	}

	count := 0
	for _, e := range notifier.captured() {
		if e.Kind == notify.KindServiceEnrollmentSourceRefused {
			count++
		}
	}
	if count != 2 {
		t.Errorf("got %d refusal notifications, want one per refusal", count)
	}
}

// TestEnrollmentRetrieve_ShouldNotCountARefusalAsARedemption covers the
// summary a code's row shows ("redeemed N times, last ..."): a refused
// attempt is in the retrieval log, and is not a redemption.
func TestEnrollmentRetrieve_ShouldNotCountARefusalAsARedemption(t *testing.T) {
	t.Parallel()

	svc, enrollment, _, code := lockedEnrollmentFixture(t, time.Hour)

	if _, err := enrollment.Retrieve(context.Background(), code, "198.51.100.7"); err == nil {
		t.Fatal("Retrieve() accepted a refused address")
	}

	var row model.Enrollment
	if err := svc.db.First(&row).Error; err != nil {
		t.Fatalf("failed to read the enrollment: %v", err)
	}
	counts, err := enrollment.retrievalCounts(context.Background(), []string{row.ID})
	if err != nil {
		t.Fatalf("retrievalCounts() error = %v", err)
	}
	if counts[row.ID] != 0 {
		t.Errorf("got %d redemptions, want 0 after only a refusal", counts[row.ID])
	}
	latest, err := enrollment.latestRetrievals(context.Background(), []string{row.ID})
	if err != nil {
		t.Fatalf("latestRetrievals() error = %v", err)
	}
	if at, ok := latest[row.ID]; ok {
		t.Errorf("got a last redemption at %v, want none after only a refusal", at)
	}
}

// TestMarkRetrievalOutcome_ShouldRecordAfterTheCallerHangsUp covers the
// commonest sign failure: the client gives up waiting, which cancels the
// request context the outcome is then written under.
func TestMarkRetrievalOutcome_ShouldRecordAfterTheCallerHangsUp(t *testing.T) {
	t.Parallel()

	svc, enrollment, _, _ := lockedEnrollmentFixture(t, time.Hour)

	var row model.Enrollment
	if err := svc.db.First(&row).Error; err != nil {
		t.Fatalf("failed to read the enrollment: %v", err)
	}
	retrieval := model.EnrollmentRetrieval{ID: "r-hung-up", EnrollmentID: row.ID, SourceIP: "203.0.113.50", RetrievedAt: time.Now(), CertificateSerial: 7}
	if err := svc.db.Create(&retrieval).Error; err != nil {
		t.Fatalf("failed to seed the retrieval row: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	enrollment.markRetrievalOutcome(ctx, retrieval.ID, model.RetrievalOutcomeSignFailed)

	var got model.EnrollmentRetrieval
	if err := svc.db.First(&got, "id = ?", retrieval.ID).Error; err != nil {
		t.Fatalf("failed to read the retrieval row: %v", err)
	}
	if got.Outcome == nil || *got.Outcome != model.RetrievalOutcomeSignFailed {
		t.Errorf("got outcome %v, want sign_failed", got.Outcome)
	}
}

// TestRetrievalNetworksOf_ShouldNotShowACorruptLockAsNoLock covers the two
// readers of the stored lock agreeing: one that refuses every address must
// not be displayed as no lock at all.
func TestRetrievalNetworksOf_ShouldNotShowACorruptLockAsNoLock(t *testing.T) {
	t.Parallel()

	for _, stored := range []string{`not json`, `["203.0.113.0/24","nonsense"]`} {
		permitted, err := retrievalLockPermits(&stored, "203.0.113.50")
		if permitted || err == nil {
			t.Errorf("retrievalLockPermits(%q) = %v, %v; want a refusal and an error", stored, permitted, err)
		}
		got := RetrievalNetworksOf(model.Enrollment{RetrievalNetworks: &stored})
		if len(got) != 1 || got[0] != RetrievalLockUnreadable {
			t.Errorf("RetrievalNetworksOf(%q) = %v, want the unreadable marker", stored, got)
		}
	}
}
