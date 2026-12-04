package controller

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/mnestor/ssoossh/internal/apitypes"
	"github.com/mnestor/ssoossh/server/config"
	"github.com/mnestor/ssoossh/server/model"
	"github.com/mnestor/ssoossh/server/service"
	"github.com/mnestor/ssoossh/server/webtypes"
)

// Converters from the server's internal types to the web UI's wire shapes.
// The shapes themselves live in server/webtypes, which is what tygo reads to
// generate the frontend's TypeScript — keeping them in a package of their
// own means the generator sees wire types and nothing else. docs/openapi.yaml
// is the wire contract itself; https://mnestor.github.io/ssoossh/internals/wire-types/
// explains how the two are kept from drifting.
//
// New endpoints use the {data, error} envelope from
// .claude/rules/server-api.md. The older client-facing endpoints
// (create/approve/events) return bare payloads instead; they are left alone
// because internal/api already depends on their shape.

// respondData writes payload in the success half of the {data, error}
// envelope. The error half is written by middleware.ErrorHandlerMiddleware,
// which is why handlers here return errors via c.Error rather than
// responding directly.
func respondData(c *gin.Context, payload any) {
	c.JSON(http.StatusOK, gin.H{"data": payload, "error": nil})
}

// handleError registers err on g for middleware.ErrorHandlerMiddleware to
// write into the error half of the {data, error} envelope. Callers still
// need their own `return` immediately after — this only registers the
// error, it doesn't stop the handler.
func handleError(g *gin.Context, err error) {
	_ = g.Error(err) //nolint:errcheck // g.Error only registers the error for the error-handler middleware and echoes it back; it never fails.
}

// orEmpty returns s, or a non-nil empty slice if s is nil — for wire-shape
// fields that must serialize as [] rather than null.
func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// newCurrentUserResponse converts the session identity to its wire shape.
// The three access flags are display-only: the server re-checks the matching
// Grants* rule on every scoped request, so the UI hiding or showing an
// affordance changes nothing about what this session can actually fetch.
// All three are reported rather than only the narrowest, because the roles
// nest and an admin who is told only "auditor" cannot tell that from an
// account that really is auditor-only. Extra is hydrated from
// the users table by subject, since it is a stored attribute independent of
// the session. Malformed JSON degrades to empty rather than erroring.
func newCurrentUserResponse(identity *service.Identity, c *config.Config, db any, subject string) webtypes.CurrentUserResponse {
	// The users row is the OIDC half of the extras and the fallback for a
	// session whose identity was never refreshed. A refreshed identity
	// carries the merged set — OIDC claims with the directory values over
	// the top — and that is what the rest of the server evaluates, so it
	// wins where the two disagree.
	extra := hydrateExtraFields(db, subject)
	for name, value := range identity.EffectiveExtra() {
		extra[name] = value
	}
	return webtypes.CurrentUserResponse{
		Subject:         identity.Subject,
		Username:        identity.Username,
		Email:           identity.Email,
		Name:            identity.DisplayName,
		Groups:          orEmpty(identity.Groups),
		OtherAccounts:   orEmpty(identity.OtherAccounts),
		ServiceAccounts: orEmpty(identity.ServiceAccounts),
		// The picker's list and the "these are your own accounts" subset are
		// resolved here, from the same helpers the approval check uses, so
		// the page never has to reimplement the policy.
		ApprovableServiceAccounts: orEmpty(service.ApprovableServiceAccounts(identity, c.CertOptions.Service.AllowUserAccounts)),
		UserOwnServiceAccounts:    orEmpty(service.UserOwnServiceAccounts(identity, c.CertOptions.Service.AllowUserAccounts)),
		Extra:                     extra,
		IsAdmin:                   c.Admin.GrantsAdmin(identity.Groups),
		IsSOC:                     c.Admin.GrantsSOC(identity.Groups),
		IsAuditor:                 c.Admin.GrantsAuditor(identity.Groups),
		IsNSSKeyAdmin:             c.Admin.GrantsNSSKeyAdmin(identity.Groups),
		NSSEnabled:                c.NSS.Enabled,
	}
}

// hydrateExtraFields queries the users table for the given subject and decodes
// its ExtraFields JSON. Returns an empty map if db is nil, no row exists for
// the subject, or the JSON is malformed (warning logged). Always returns a
// non-nil map.
func hydrateExtraFields(db any, subject string) map[string]any {
	if db == nil {
		return make(map[string]any)
	}

	var user model.User

	// Try to call a method on db to load the user. The real *gorm.DB
	// implementation chains Where().First(); test mocks can do the same.
	if userGetter, ok := db.(interface {
		GetUser(string, *model.User) error
	}); ok {
		// Test mock interface.
		if err := userGetter.GetUser(subject, &user); err != nil {
			return make(map[string]any)
		}
	} else if gormDB, ok := db.(*gorm.DB); ok {
		// Real *gorm.DB.
		gormDB.Where("subject = ?", subject).First(&user)
	} else {
		// Unknown type, return empty.
		return make(map[string]any)
	}

	if user.Subject == "" {
		return make(map[string]any)
	}

	// Decode the ExtraFields JSON.
	if user.ExtraFields == "" {
		return make(map[string]any)
	}

	var extra map[string]any
	if err := json.Unmarshal([]byte(user.ExtraFields), &extra); err != nil {
		slog.Warn("failed to decode user's stored extra fields", slog.String("error", err.Error()))
		return make(map[string]any)
	}

	if extra == nil {
		return make(map[string]any)
	}
	return extra
}

// newRequestDetailResponse converts a service.RequestDetail to its wire
// shape.
func newRequestDetailResponse(d *service.RequestDetail) webtypes.RequestDetailResponse {
	resp := webtypes.RequestDetailResponse{
		ID:            d.Request.ID,
		Type:          d.Request.Type,
		Status:        d.Request.Status,
		SourceIP:      d.Request.SourceIP,
		LocalUsername: d.Request.LocalUsername,
		LocalHostname: d.Request.LocalHostname,
		TargetAccount: d.Request.Username,
		Hostname:      d.Request.Hostname,
		PAMService:    d.Request.PAMService,
		TTY:           d.Request.TTY,
		RemoteHost:    d.Request.RemoteHost,

		RequestingUser:        d.Request.RequestingUser,
		Process:               d.Request.Process,
		CallerUID:             d.Request.CallerUID,
		CallerGID:             d.Request.CallerGID,
		CallerPID:             d.Request.CallerPID,
		CallerPPID:            d.Request.CallerPPID,
		MachineID:             d.Request.MachineID,
		OS:                    d.Request.OS,
		Client:                d.Request.Client,
		ClientMode:            d.Request.ClientMode,
		ClientTime:            d.Request.ClientTime,
		TrustedCAFingerprints: d.TrustedCAFingerprints,

		ExpiresAt:    d.ExpiresAt,
		PublicKey:    d.Request.PublicKey,
		Principals:   orEmpty(d.Principals),
		ValidSeconds: int(d.ValidDuration.Seconds()),
		Requested:    newCertificateOptionsResponse(d.Requested),
		Granted:      newCertificateOptionsResponse(d.Narrowed),
		// Offered to the approver as the choosable set. Only the service
		// type has a picker today; sending the ceiling regardless costs a
		// short list and keeps the response shape the same for every type.
		SelectableExtensions: d.SelectableExtensions,
		SourceAddressPolicy:  newSourceAddressPolicyResponse(d.SourceAddressPolicy),
		ClientPolicy:         newClientPolicyResponse(d.ClientPolicy),
		CreatedAt:            d.Request.CreatedAt,
		ApprovalURL:          approvalURL(d.Request.ID),
		// Detail binds the request to the caller, so reaching this point at
		// all means they own it. Present as a field anyway so the UI does
		// not have to infer ownership from the absence of an error.
		IsOwnedByYou:  true,
		AlreadyClosed: d.Request.Status != model.CertificateRequestStatusPending,
	}

	if d.Decision != nil {
		setDecisionFields(&resp, d.Decision)
	}

	return resp
}

// setDecisionFields maps decision's fields onto resp's Decided* fields. Who
// ever sees a populated response is documented on
// webtypes.RequestDetailResponse's doc comment — the request-detail
// endpoint only ever shows this to the single identity bound to the
// request.
func setDecisionFields(resp *webtypes.RequestDetailResponse, decision *model.CertificateRequestDecision) {
	resp.DecidedByOutcome = string(decision.Outcome)
	resp.DecidedBySubject = decision.Subject
	resp.DecidedByUsername = decision.Username
	resp.DecidedByEmail = decision.Email
	resp.DecidedSourceIP = decision.SourceIP
	resp.DecidedUserAgent = decision.UserAgent
	resp.DecidedAcceptLanguage = decision.AcceptLanguage
	resp.DecidedForwardedFor = decision.ForwardedFor
	decidedAt := decision.DecidedAt
	resp.DecidedAt = &decidedAt

	resp.DecidedByGroups = decodeDecisionStringList("groups", decision.Groups)
	resp.DecidedByOtherAccounts = decodeDecisionStringList("other_accounts", decision.OtherAccounts)
	resp.DecidedByServiceAccounts = decodeDecisionStringList("service_accounts", decision.ServiceAccounts)
	resp.DecidedPrincipals, resp.DecidedGrantedOptions, resp.DecidedPolicyExplanation = decodeDecisionGrant(decision)
}

// decodeDecisionGrant reads the decision's content columns back for a
// response: the principals list, the granted options, and the policy
// explanation passed through as the JSON document it is. Empty columns
// (denials, rows predating them) read as absent, never as an error.
func decodeDecisionGrant(decision *model.CertificateRequestDecision) ([]string, *webtypes.CertificateOptionsResponse, string) {
	principals := decodeDecisionStringList("principals", decision.Principals)
	var granted *webtypes.CertificateOptionsResponse
	if decision.GrantedOptions != "" {
		var opts service.RequestedOptions
		if err := json.Unmarshal([]byte(decision.GrantedOptions), &opts); err != nil {
			slog.Warn("could not decode a decision's granted options",
				"decision_id", decision.ID, "error", err)
		} else {
			g := newCertificateOptionsResponse(opts)
			granted = &g
		}
	}
	return principals, granted, decision.PolicyExplanation
}

// setDecisionFieldsOnCertificate maps decision's fields onto a certificate
// response's Decided* fields.
func setDecisionFieldsOnCertificate(resp *webtypes.CertificateResponse, decision *model.CertificateRequestDecision) {
	resp.DecidedByOutcome = string(decision.Outcome)
	resp.DecidedBySubject = decision.Subject
	resp.DecidedByUsername = decision.Username
	resp.DecidedByEmail = decision.Email
	resp.DecidedSourceIP = decision.SourceIP
	resp.DecidedUserAgent = decision.UserAgent
	resp.DecidedAcceptLanguage = decision.AcceptLanguage
	resp.DecidedForwardedFor = decision.ForwardedFor
	decidedAt := decision.DecidedAt
	resp.DecidedAt = &decidedAt

	resp.DecidedByGroups = decodeDecisionStringList("groups", decision.Groups)
	resp.DecidedByOtherAccounts = decodeDecisionStringList("other_accounts", decision.OtherAccounts)
	resp.DecidedByServiceAccounts = decodeDecisionStringList("service_accounts", decision.ServiceAccounts)
	resp.DecidedPrincipals, resp.DecidedGrantedOptions, resp.DecidedPolicyExplanation = decodeDecisionGrant(decision)
}

// decodeDecisionStringList decodes a JSON-encoded []string column from
// model.CertificateRequestDecision. A parse failure logs and returns nil
// rather than failing the whole response — this is audit data, not a
// security decision on the read path.
func decodeDecisionStringList(field, raw string) []string {
	if raw == "" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		slog.Error("failed to decode certificate request decision field", "field", field, "error", err)
		return nil
	}
	return out
}

// newAccountHoldersResponse converts the resolved holders for the wire.
//
// The list is made rather than declared because it is validate:"required"
// and typed as an array in the generated TypeScript: an account nobody
// known holds would otherwise be a nil slice, which marshals as null, and
// null where an array was promised is what stops a panel rendering at all.
func newAccountHoldersResponse(holders service.AccountHolders) webtypes.AccountHoldersResponse {
	out := webtypes.AccountHoldersResponse{
		ServiceAccount: holders.ServiceAccount,
		Holders:        make([]webtypes.AccountHolderResponse, 0, len(holders.Holders)),
	}
	for _, holder := range holders.Holders {
		out.Holders = append(out.Holders, webtypes.AccountHolderResponse{
			UserID:   holder.UserID,
			Username: holder.Username,
			Name:     holder.Name,
			Email:    holder.Email,
			Disabled: holder.Disabled,
			Own:      holder.Own,
		})
	}
	return out
}

// newServiceEnrollmentsResponse converts the caller's enrollments to their
// wire shape.
//
// Enrollment.Code is present on every row this walks and is deliberately
// not read: see webtypes.ServiceEnrollmentResponse for why the page that
// consumes this must never be able to show it.
func newServiceEnrollmentsResponse(enrollments []service.ServiceEnrollment, expiringSoon time.Duration) webtypes.ServiceEnrollmentsResponse {
	out := webtypes.ServiceEnrollmentsResponse{
		Enrollments:         make([]webtypes.ServiceEnrollmentResponse, 0, len(enrollments)),
		ExpiringSoonSeconds: int(expiringSoon / time.Second),
	}
	for _, e := range enrollments {
		out.Enrollments = append(out.Enrollments, newServiceEnrollmentResponse(e))
	}
	return out
}

// newServiceEnrollmentResponse converts one enrollment to its wire shape.
func newServiceEnrollmentResponse(e service.ServiceEnrollment) webtypes.ServiceEnrollmentResponse {
	resp := webtypes.ServiceEnrollmentResponse{
		ID:                   e.Enrollment.ID,
		ServiceAccount:       e.Enrollment.ServiceAccount,
		ApprovedByUsername:   e.ApproverUsername,
		Principals:           orEmpty(e.Principals),
		KeyID:                e.Enrollment.KeyID,
		PublicKeyFingerprint: e.Fingerprint,
		Options:              newCertificateOptionsResponse(e.Options),
		CreatedAt:            e.Enrollment.CreatedAt,
		ExpiresAt:            e.Enrollment.ExpiresAt,
		FirstRedeemedAt:      e.Enrollment.RedeemedAt,
		LastRetrievedAt:      e.LastRetrievedAt,
		RetrievalCount:       e.RetrievalCount,
		NotificationEmail:    e.Enrollment.NotificationEmail,
		RetrievalNetworks:    nilIfEmpty(service.RetrievalNetworksOf(e.Enrollment)),
	}

	if e.Enrollment.CertificateRequestID != nil {
		resp.CertificateRequestID = *e.Enrollment.CertificateRequestID
	}

	// Left absent for a row predating the split between the code's lifetime
	// and the certificate's, where ExpiresAt bounded both — the same
	// distinction EnrollmentService.Retrieve honors. Reporting the code's
	// window as the certificate's would be a lie about what a redemption
	// hands out.
	if e.Enrollment.CertificateDurationSeconds != nil {
		seconds := int(*e.Enrollment.CertificateDurationSeconds)
		resp.CertificateValidSeconds = &seconds
	}

	return resp
}

// newCertificateOptionsResponse converts resolved options to their wire
// shape, normalizing nil slices to empty ones.
func newCertificateOptionsResponse(o service.RequestedOptions) webtypes.CertificateOptionsResponse {
	return webtypes.CertificateOptionsResponse{
		Extensions:               orEmpty(o.Extensions),
		ForceCommand:             o.ForceCommand,
		SourceAddresses:          o.SourceAddresses,
		TemporarySourceAddresses: o.TemporarySourceAddresses,
		NoTouchRequired:          o.NoTouchRequired,
	}
}

// newCertificateResponsesWithDecisions converts certificate+decision pairs to
// their wire shape, including decision-audit data when available.
func newCertificateResponsesWithDecisions(certsWithDecisions []service.CertificateWithDecision) []webtypes.CertificateResponse {
	out := make([]webtypes.CertificateResponse, 0, len(certsWithDecisions))
	for _, cd := range certsWithDecisions {
		resp := webtypes.CertificateResponse{
			ID:           cd.Certificate.ID,
			Type:         cd.Certificate.Type,
			SerialNumber: cd.Certificate.SerialNumber,
			KeyID:        cd.Certificate.KeyID,
			Principals:   cd.Certificate.Principals,
			Fingerprint:  cd.Certificate.PublicKeyFingerprint,
			IssuedAt:     cd.Certificate.IssuedAt,
			ExpiresAt:    cd.Certificate.ExpiresAt,
		}

		// Populate decision fields if a decision record exists.
		if cd.Decision != nil {
			setDecisionFieldsOnCertificate(&resp, cd.Decision)
			// The reported "user@host" and PAM service, not the whole
			// host-context snapshot setReportedContextOnCertificate copies:
			// a row leads with what asked for the certificate and names what
			// a PAM row was for (sudo, su, sshd), and the rest of the context
			// is a question asked of one certificate.
			resp.ReportedUsername = cd.Decision.ReportedUsername
			resp.ReportedHostname = cd.Decision.ReportedHostname
			resp.ReportedService = cd.Decision.PAMService
		}

		// Only a service certificate has one. It is what says where this
		// particular certificate was fetched from, as opposed to where the
		// code it came from was approved.
		if cd.Retrieval != nil {
			retrievedAt := cd.Retrieval.RetrievedAt
			resp.RetrievedSourceIP = cd.Retrieval.SourceIP
			resp.RetrievedAt = &retrievedAt
			resp.EnrollmentID = cd.Retrieval.EnrollmentID
		}

		out = append(out, resp)
	}
	return out
}

// newCertificateListResponse converts paginated certificate+decision pairs to
// their wire shape, wrapped in a CertificateListResponse with cursor.
func newCertificateListResponse(certsWithDecisions []service.CertificateWithDecision, nextCursor *string) webtypes.CertificateListResponse {
	return webtypes.CertificateListResponse{
		Certificates: newCertificateResponsesWithDecisions(certsWithDecisions),
		NextCursor:   nextCursor,
	}
}

// newDeniedRequestListResponse converts denied decisions to their wire
// shape, wrapped with the cursor for the next page.
func newDeniedRequestListResponse(denials []service.DeniedRequest, nextCursor *string) webtypes.DeniedRequestListResponse {
	out := make([]webtypes.DeniedRequestResponse, 0, len(denials))
	for _, d := range denials {
		out = append(out, webtypes.DeniedRequestResponse{
			ID:                   d.Decision.ID,
			CertificateRequestID: d.Decision.CertificateRequestID,
			Type:                 d.Type,
			DecidedAt:            d.Decision.DecidedAt,
			DecidedSourceIP:      d.Decision.SourceIP,
			ReportedUsername:     d.Decision.ReportedUsername,
			ReportedHostname:     d.Decision.ReportedHostname,
			PAMService:           d.Decision.PAMService,
			TTY:                  d.Decision.TTY,
			RemoteHost:           d.Decision.RemoteHost,
			Client:               d.Decision.Client,
		})
	}
	return webtypes.DeniedRequestListResponse{Denials: out, NextCursor: nextCursor}
}

// newCertificateResponseFromWithDecision converts a single certificate+decision pair
// to its wire shape for the detail endpoint.
func newCertificateResponseFromWithDecision(cd service.CertificateWithDecision) webtypes.CertificateResponse {
	resp := webtypes.CertificateResponse{
		ID:           cd.Certificate.ID,
		Type:         cd.Certificate.Type,
		SerialNumber: cd.Certificate.SerialNumber,
		KeyID:        cd.Certificate.KeyID,
		Principals:   cd.Certificate.Principals,
		Fingerprint:  cd.Certificate.PublicKeyFingerprint,
		IssuedAt:     cd.Certificate.IssuedAt,
		ExpiresAt:    cd.Certificate.ExpiresAt,
	}

	if cd.Decision != nil {
		setDecisionFieldsOnCertificate(&resp, cd.Decision)
	}

	if cd.Retrieval != nil {
		retrievedAt := cd.Retrieval.RetrievedAt
		resp.RetrievedSourceIP = cd.Retrieval.SourceIP
		resp.RetrievedAt = &retrievedAt
		resp.EnrollmentID = cd.Retrieval.EnrollmentID
	}

	setIssuedOptionsOnCertificate(&resp, cd.Certificate)
	if cd.Decision != nil {
		setReportedContextOnCertificate(&resp, cd.Decision)
	}

	return resp
}

// setReportedContextOnCertificate copies the decision's host-context
// snapshot onto the wire shape: what the requester said it was, on the
// certificate that came out of it.
//
// Only the detail endpoint calls it, the same split
// setIssuedOptionsOnCertificate makes -- this is a question asked of one
// certificate, and nine strings per row is payload a history page never
// displays.
//
// Empty fields are simply empty. A decision predating the snapshot whose
// request had already been pruned has nothing to report, and a user
// certificate has no PAM service or terminal, so both cases end up with
// omitted keys rather than a distinction the UI would have to explain.
func setReportedContextOnCertificate(resp *webtypes.CertificateResponse, decision *model.CertificateRequestDecision) {
	resp.ReportedUsername = decision.ReportedUsername
	resp.ReportedHostname = decision.ReportedHostname
	resp.ReportedService = decision.PAMService
	resp.ReportedTTY = decision.TTY
	resp.ReportedRemoteHost = decision.RemoteHost
	resp.ReportedRequestingUser = decision.RequestingUser
	resp.ReportedProcess = decision.Process
	resp.ReportedMachineID = decision.MachineID
	resp.ReportedClient = decision.Client
}

// setIssuedOptionsOnCertificate decodes the certificate audit row's two JSON
// columns onto the wire shape. Only the detail endpoint calls it: these are
// what the certificate actually grants, which is a question asked of one
// certificate rather than of a page of them.
//
// Best effort on purpose. A column that will not decode is a corrupt audit
// row, and the rest of the record is still worth showing -- failing the
// request would hide the certificate entirely over a field nobody navigated
// here for. The warning is what makes the corruption findable.
func setIssuedOptionsOnCertificate(resp *webtypes.CertificateResponse, cert model.Certificate) {
	if cert.Extensions != "" {
		var extensions []string
		if err := json.Unmarshal([]byte(cert.Extensions), &extensions); err != nil {
			slog.Warn("could not decode the extensions on a certificate audit row",
				"certificate_id", cert.ID, "error", err)
		} else {
			resp.Extensions = extensions
		}
	}

	if cert.CriticalOptions != "" {
		var criticalOptions map[string]string
		if err := json.Unmarshal([]byte(cert.CriticalOptions), &criticalOptions); err != nil {
			slog.Warn("could not decode the critical options on a certificate audit row",
				"certificate_id", cert.ID, "error", err)
		} else {
			resp.CriticalOptions = criticalOptions
		}
	}
}

// newClientPolicyResponse converts the requesting machine's asserted policy
// for the wire, or nil when it asserted none.
func newClientPolicyResponse(policy *apitypes.ClientPolicy) *webtypes.ClientPolicyResponse {
	if policy == nil {
		return nil
	}
	return &webtypes.ClientPolicyResponse{
		ForbiddenExtensions: policy.ForbiddenExtensions,
		FIPS:                policy.FIPS,
	}
}

// newSourceAddressPolicyResponse maps the service type's source-address
// settings onto the wire, or nil for a type that has none.
func newSourceAddressPolicyResponse(p *service.SourceAddressPolicy) *webtypes.SourceAddressPolicyResponse {
	if p == nil {
		return nil
	}
	axis := func(a service.SourceAddressAxisSettings) webtypes.SourceAddressAxisResponse {
		return webtypes.SourceAddressAxisResponse{
			Mode:              a.Mode,
			MaxExpansionIPv4:  a.MaxExpansionIPv4,
			MaxExpansionIPv6:  a.MaxExpansionIPv6,
			DefaultPrefixIPv4: a.DefaultPrefixIPv4,
			DefaultPrefixIPv6: a.DefaultPrefixIPv6,
			AllowedNetworks:   orEmpty(a.AllowedNetworks),
			MaxEntries:        a.MaxEntries,
		}
	}
	return &webtypes.SourceAddressPolicyResponse{Pin: axis(p.Pin), Retrieval: axis(p.Retrieval)}
}

// newEnrollmentRetrievalResponse converts one retrieval log row to its wire
// shape.
func newEnrollmentRetrievalResponse(r model.EnrollmentRetrieval) webtypes.EnrollmentRetrievalResponse {
	resp := webtypes.EnrollmentRetrievalResponse{
		RetrievedAt:       r.RetrievedAt,
		SourceIP:          r.SourceIP,
		CertificateSerial: r.CertificateSerial,
		Succeeded:         r.Succeeded,
	}
	if r.Outcome != nil {
		resp.Outcome = *r.Outcome
	}
	return resp
}

// nilIfEmpty turns an empty list into nil, so an omitempty field is left
// out rather than sent as [].
func nilIfEmpty[T any](s []T) []T {
	if len(s) == 0 {
		return nil
	}
	return s
}
