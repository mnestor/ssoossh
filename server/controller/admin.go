package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/mnestor/ssoossh/server/config"
	"github.com/mnestor/ssoossh/server/middleware"
	"github.com/mnestor/ssoossh/server/model"
	"github.com/mnestor/ssoossh/server/notify"
	"github.com/mnestor/ssoossh/server/service"
	"github.com/mnestor/ssoossh/server/utils/errorresponses"
	"github.com/mnestor/ssoossh/server/utils/paging"
	"github.com/mnestor/ssoossh/server/webtypes"
)

// NewAdminController registers admin-, SOC- and auditor-scoped routes on
// group. The effective config is admin-only. SOC routes take admin or SOC
// group membership. Auditor routes require auditor-level access, which
// admin and SOC membership also satisfy since auditor is a child role of
// both. The other admin-only powers (diagnostics, identity echo, directory
// admin) live in their own controllers.
func NewAdminController(
	group *gin.RouterGroup,
	c *config.Config,
	db *gorm.DB,
	sessionAuthMiddleware gin.HandlerFunc,
	adminAuthMiddleware gin.HandlerFunc,
	socAuthMiddleware gin.HandlerFunc,
	auditorAuthMiddleware gin.HandlerFunc,
	csrfMiddleware gin.HandlerFunc,
	enrollmentService service.EnrollmentProvider,
	auditService *service.AuditService,
) {
	a := &adminController{config: c, db: db, enrollmentService: enrollmentService, audit: auditService}

	// Admin route. Viewing the effective config is admin's alone
	// (SSOOSSH.md), like diagnostics and identity echo.
	adminGroup := group.Group("/admin", sessionAuthMiddleware, adminAuthMiddleware)
	adminGroup.GET("/config", a.effectiveConfigHandler)

	// SOC routes (account writes: admin or SOC group). SOC
	// holds expiring an enrollment and both halves of a user disable:
	// whoever can contain an account can also release it, so a SOC disable
	// of every admin never needs a database edit to undo. Every re-enable
	// takes a reason and is audited with its actor (issue #127).
	socGroup := group.Group("/admin", sessionAuthMiddleware, socAuthMiddleware, csrfMiddleware)
	socGroup.PATCH("/enrollments/:id/expire", a.expireEnrollmentHandler)
	socGroup.PATCH("/users/:id/disable", a.disableUserHandler)
	socGroup.PATCH("/users/:id/enable", a.enableUserHandler)

	// Auditor routes (read-only operations)
	auditorGroup := group.Group("/admin", sessionAuthMiddleware, auditorAuthMiddleware)
	auditorGroup.GET("/users", a.listUsersHandler)
	auditorGroup.GET("/users/:id", a.getUserHandler)
	auditorGroup.GET("/certificates/history", a.certificateHistoryHandler)
	auditorGroup.GET("/enrollments", a.listEnrollmentsHandler)
	auditorGroup.GET("/enrollments/:id", a.getEnrollmentDetailHandler)
	auditorGroup.GET("/audit", a.auditFeedHandler)
	auditorGroup.GET("/users/:id/audit", a.userAuditHandler)
}

// adminController handles admin and auditor-scoped HTTP routes.
type adminController struct {
	config            *config.Config
	db                *gorm.DB
	enrollmentService service.EnrollmentProvider
	// audit records the privileged views and the containment actions this
	// controller performs. Nil in tests that do not exercise auditing.
	audit *service.AuditService
}

// auditRecord records one event when an auditor is wired. Privileged views
// audit through here, and a failed insert never fails the read it
// describes — see service.AuditService.Record.
func (a *adminController) auditRecord(g *gin.Context, event service.AuditEvent) {
	if a.audit == nil {
		return
	}
	a.audit.Record(g.Request.Context(), event)
}

// auditActor snapshots the calling identity as an event actor, resolving
// its users-row id for the timeline grouping key. A lookup miss yields a
// snapshot without the key rather than no event at all.
func (a *adminController) auditActor(g *gin.Context) *service.AuditSubject {
	identity, ok := middleware.Identity(g)
	if !ok {
		return nil
	}
	var user model.User
	if err := a.db.WithContext(g.Request.Context()).
		Select("id").Where("subject = ?", identity.Subject).
		First(&user).Error; err != nil {
		slog.Warn("failed to resolve the acting user for an audit event",
			"subject", identity.Subject, "error", err)
	}
	return service.AuditSubjectFromIdentity(identity, user.ID)
}

// effectiveConfigHandler handles GET /api/admin/config: returns every key of
// the server's effective configuration, grouped into sections, with secrets
// redacted.
//
// @Summary     View effective server configuration (admin only)
// @Description Returns every key of the server's effective configuration,
// @Description grouped by top-level section, with secrets redacted (CA key,
// @Description HSM PIN, client secret, cookie signing key, database
// @Description connection string, LDAP bind password, SMTP password). A
// @Description redacted key still reports whether a value is set. Useful for
// @Description debugging and audit trails.
// @Tags        admin
// @Produce     json
// @Success     200 {object} webtypes.EffectiveConfigResponse "Current effective configuration"
// @Failure     401 {object} openapidoc.ErrorEnvelope "Not authenticated"
// @Failure     403 {object} openapidoc.ErrorEnvelope "Not an admin"
// @Security    sessionCookie
// @Router      /api/admin/config [get]
func (a *adminController) effectiveConfigHandler(g *gin.Context) {
	// Not audited. The screen is read-only and reloading it is how an
	// operator uses it, so the event fired several times a minute during
	// ordinary work and buried the decisions the log exists to record. It
	// also disclosed nothing: an auditor who can read this can read every
	// other auditor route, and those are audited where they carry a subject.
	respondData(g, effectiveConfig(a.config))
}

// rootSectionName groups the server-wide switches that sit at the root of
// the config file — production, fips, the CA key, the lifetime ceilings —
// which have no top-level block of their own to be named after.
const rootSectionName = "server"

// effectiveConfig groups the configuration's leaves into the sections the
// auditor view renders, one per top-level configuration block, keeping each
// section and each setting in declaration order so the screen reads in the
// same order as the file it describes.
func effectiveConfig(c *config.Config) webtypes.EffectiveConfigResponse {
	sections := make([]webtypes.ConfigSection, 0, 16)
	position := make(map[string]int, 16)

	for _, setting := range c.Effective() {
		name := rootSectionName
		if idx := strings.Index(setting.Key, "."); idx > 0 {
			name = setting.Key[:idx]
		}

		at, seen := position[name]
		if !seen {
			at = len(sections)
			position[name] = at
			sections = append(sections, webtypes.ConfigSection{Name: name})
		}

		sections[at].Settings = append(sections[at].Settings, webtypes.ConfigSetting{
			Key:    setting.Key,
			Value:  setting.Value,
			Secret: setting.Secret,
		})
	}

	return webtypes.EffectiveConfigResponse{Sections: sections}
}

// expireEnrollmentHandler handles PATCH /api/admin/enrollments/:id/expire:
// immediately expires an enrollment, preventing future service certificate
// retrievals.
//
// @Summary     Expire an enrollment (admin or SOC)
// @Description Immediately marks an enrollment as expired, preventing future
// @Description service certificate retrievals. The operation is idempotent.
// @Tags        admin
// @Produce     json
// @Param       id path string true "Enrollment ID"
// @Param       request body webtypes.ExpireEnrollmentRequestBody true "Expiry reason (required)"
// @Success     200 {object} gin.H "Enrollment expired"
// @Failure     401 {object} openapidoc.ErrorEnvelope "Not authenticated"
// @Failure     403 {object} openapidoc.ErrorEnvelope "Not authorized as admin or SOC"
// @Failure     404 {object} openapidoc.ErrorEnvelope "Enrollment not found"
// @Security    sessionCookie
// @Router      /api/admin/enrollments/{id}/expire [patch]
func (a *adminController) expireEnrollmentHandler(g *gin.Context) {
	id := g.Param("id")
	if id == "" {
		handleError(g, fmt.Errorf("enrollment ID is required"))
		return
	}

	var req webtypes.ExpireEnrollmentRequestBody
	if err := g.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		handleError(g, &errorresponses.InvalidRequestError{Reason: "invalid request body"})
		return
	}
	reason, err := service.ValidateAuditReason(service.AuditEnrollmentExpired, req.Reason)
	if err != nil {
		handleError(g, &errorresponses.InvalidRequestError{Reason: err.Error()})
		return
	}

	// Read first so the event can name the enrollment's owner, which is
	// what puts the expiry on their timeline.
	var enrollment model.Enrollment
	if err := a.db.WithContext(g.Request.Context()).First(&enrollment, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			handleError(g, &errorresponses.NotFoundError{Resource: fmt.Sprintf("enrollment %q", id)})
			return
		}
		handleError(g, fmt.Errorf("failed to look up the enrollment being expired: %w", err))
		return
	}

	now := time.Now()
	auditEvent := service.AuditEvent{
		Action:     service.AuditEnrollmentExpired,
		Actor:      a.auditActor(g),
		Target:     &service.AuditSubject{UserID: enrollment.UserID},
		Reason:     reason,
		OccurredAt: now,
		Detail: map[string]any{
			"enrollment_id": id,
			"key_id":        enrollment.KeyID,
		},
	}

	// Update the enrollment's ExpiresAt to now, which will prevent retrieval
	// in the enrollment service.
	err = a.db.WithContext(g.Request.Context()).Transaction(func(tx *gorm.DB) error {
		// expiry_reminder_sent_at is cleared alongside the date, honoring the
		// rule that any path moving expires_at earlier releases the reminder
		// claim (see model.Enrollment.ExpiryReminderSentAt). It changes
		// nothing today — this path expires the code outright, and the sweep
		// only reminds about codes still in the future — but the invariant
		// belongs at every write of the column, not only at the ones where
		// omitting it would currently be visible.
		result := tx.Model(&adminEnrollmentModel{}).
			Where("id = ?", id).
			Updates(map[string]any{
				"expires_at":              now,
				"expiry_reminder_sent_at": nil,
			})
		if result.Error != nil {
			return result.Error
		}
		// A valid UPDATE that matched no rows returns a nil error but
		// affects zero rows: without this the handler would answer
		// {"expired": true} for an enrollment ID that does not exist,
		// contradicting its own documented 404 and telling an admin an
		// expiry happened that did not.
		if result.RowsAffected == 0 {
			return &errorresponses.NotFoundError{Resource: fmt.Sprintf("enrollment %q", id)}
		}
		if a.audit == nil {
			return nil
		}
		return a.audit.RecordTx(tx, auditEvent)
	})
	if err != nil {
		handleError(g, err)
		return
	}

	if a.audit != nil {
		a.audit.LogOnly(auditEvent)
	}

	respondData(g, gin.H{"expired": true})
}

// userStatusFilter is the admin user list's account-state filter.
type userStatusFilter string

const (
	userStatusAny      userStatusFilter = ""
	userStatusActive   userStatusFilter = "active"
	userStatusDisabled userStatusFilter = "disabled"
)

// parseUserStatusFilter reads the `status` query parameter. An unrecognized
// value is an error rather than a silent fall back to "any": a UI that asks
// for disabled accounts and is handed every account has no way to learn its
// parameter was thrown away, which is the reasoning paging.Parse applies to
// a malformed limit.
func parseUserStatusFilter(raw string) (userStatusFilter, error) {
	switch userStatusFilter(strings.TrimSpace(raw)) {
	case userStatusAny:
		return userStatusAny, nil
	case userStatusActive:
		return userStatusActive, nil
	case userStatusDisabled:
		return userStatusDisabled, nil
	default:
		return userStatusAny, &errorresponses.InvalidRequestError{
			Reason: fmt.Sprintf("status must be %q or %q, got %q", userStatusActive, userStatusDisabled, raw),
		}
	}
}

// userDirectoryOrder is the ORDER BY of the admin user list. Users with a
// name come first, by name ignoring case; users without one follow, by
// username. Username and id break the remaining ties, and id is unique, so
// the order is total and the keyset seek in userDirectorySeek can resume it
// exactly.
//
// LOWER() is ASCII-only on SQLite and collation-aware on Postgres. Each
// backend's order is deterministic, but the two can disagree on non-ASCII
// names. display_name and username are NOT NULL in both schemas, so there is
// no NULL case to order.
const userDirectoryOrder = "(display_name = '') ASC, LOWER(display_name) ASC, LOWER(username) ASC, id ASC"

// userDirectoryCursor is the cursor user's place in userDirectoryOrder. The
// lowered keys are read back from the database rather than lowered in Go, so
// the seek compares them exactly as the ORDER BY does on each backend.
type userDirectoryCursor struct {
	ID          string
	DisplayName string
	NameKey     string
	UsernameKey string
}

// userDirectorySeek looks up the user after names and returns the WHERE
// fragment that resumes userDirectoryOrder after them. Only the cursor's
// position is read, so it need not match the search or the state filter;
// an id that names no user is an InvalidRequestError.
//
// The order's first key is whether the name is empty, so the predicate
// splits on the cursor's side of it: after a named user come the named users
// sorting later and then every unnamed one; after an unnamed user, only the
// unnamed users sorting later.
func userDirectorySeek(db *gorm.DB, after string) (string, []any, error) {
	var cursor userDirectoryCursor
	err := db.Model(&model.User{}).
		Select("id, display_name, LOWER(display_name) AS name_key, LOWER(username) AS username_key").
		Where("id = ?", after).
		Take(&cursor).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil, paging.UnknownCursor()
	}
	if err != nil {
		return "", nil, fmt.Errorf("failed to look up the user cursor: %w", err)
	}

	byUsername := "(LOWER(username) > ? OR (LOWER(username) = ? AND id > ?))"
	if cursor.DisplayName == "" {
		return "(display_name = '' AND " + byUsername + ")",
			[]any{cursor.UsernameKey, cursor.UsernameKey, cursor.ID}, nil
	}
	return "(display_name = '' OR LOWER(display_name) > ? OR (LOWER(display_name) = ? AND " + byUsername + "))",
		[]any{cursor.NameKey, cursor.NameKey, cursor.UsernameKey, cursor.UsernameKey, cursor.ID}, nil
}

// listUsersHandler handles GET /api/admin/users: returns a paginated,
// searchable list of all users for auditor review.
//
// @Summary     List all users (auditor-only)
// @Description Returns a paginated list of users, searchable by name,
// @Description username, email, or subject, and filterable by account state.
// @Description Useful for user directory and audit.
// @Description Ordered by name ignoring case (users with no name last, by username), then username, then id.
// @Description Uses cursor-based pagination (not offset): pass the previous page's next_cursor as after.
// @Tags        admin
// @Produce     json
// @Param       after query string false "User ID to start after (cursor): the previous page's next_cursor"
// @Param       limit query int false "Page size (default 25, max 100)" example(25)
// @Param       q query string false "Search term matched against name, username, email, and subject" example(alice)
// @Param       status query string false "Account state filter: active or disabled; omitted returns both" Enums(active, disabled)
// @Success     200 {object} webtypes.AdminUsersListResponse "User list"
// @Failure     400 {object} openapidoc.ErrorEnvelope "Invalid paging/search parameters, an after that names no user, or offset"
// @Failure     401 {object} openapidoc.ErrorEnvelope "Not authenticated"
// @Failure     403 {object} openapidoc.ErrorEnvelope "Not authorized as auditor"
// @Security    sessionCookie
// @Router      /api/admin/users [get]
func (a *adminController) listUsersHandler(g *gin.Context) {
	params, err := paging.Parse(g.Request.URL.Query())
	if err != nil {
		handleError(g, err)
		return
	}

	status, err := parseUserStatusFilter(g.Query("status"))
	if err != nil {
		handleError(g, err)
		return
	}

	// Search over the name, username, email, and subject. display_name is
	// in the set because the list shows it as its first column: a directory
	// whose leading column cannot be searched sends anyone looking for a
	// person to scroll instead, which is what the search box exists to
	// avoid.
	//
	// Model() rather than relying on the destination type: Count runs before
	// any Find, so without a model named here gorm has no table to count and
	// fails with "Table not set". The Find below would have inferred it from
	// the slice, which is why this only broke on the count.
	whereSQL, args := paging.Filter(params.Query, "display_name", "username", "email", "subject")
	q := a.db.WithContext(g.Request.Context()).Model(&model.User{})
	if whereSQL != "" {
		q = q.Where(whereSQL, args...)
	}
	// Applied before the count, so the pager describes the filtered set
	// rather than the whole table.
	switch status {
	case userStatusActive:
		q = q.Where("disabled_at IS NULL")
	case userStatusDisabled:
		q = q.Where("disabled_at IS NOT NULL")
	case userStatusAny:
	}

	total, err := paging.Count(q.Session(&gorm.Session{}))
	if err != nil {
		handleError(g, fmt.Errorf("failed to count users: %w", err))
		return
	}

	if params.After != "" {
		where, args, err := userDirectorySeek(a.db.WithContext(g.Request.Context()), params.After)
		if err != nil {
			handleError(g, err)
			return
		}
		q = q.Where(where, args...)
	}

	// Ordered so a human can scan the directory, and total so the seek
	// above resumes it exactly. One extra row says whether there is more.
	q = q.Order(userDirectoryOrder).Limit(params.Limit + 1)

	var users []model.User
	if err := q.Find(&users).Error; err != nil {
		handleError(g, fmt.Errorf("failed to list users: %w", err))
		return
	}
	users, next := paging.Trim(users, params.Limit, func(u model.User) string { return u.ID })

	// Resolve every "disabled by" name in one query rather than one per
	// disabled row: this page is up to 100 users, and a lookup inside the
	// loop below made the directory's cost scale with how much of the
	// organization had been disabled.
	disablerNames, err := a.lookupUsernames(g.Request.Context(), disablerIDs(users))
	if err != nil {
		handleError(g, fmt.Errorf("failed to resolve who disabled these users: %w", err))
		return
	}

	summaries := make([]webtypes.AdminUserSummary, len(users))
	for i, u := range users {
		summary := webtypes.AdminUserSummary{
			ID:        u.ID,
			Username:  u.Username,
			Name:      u.DisplayName,
			Email:     u.Email,
			Subject:   u.Subject,
			CreatedAt: u.CreatedAt,
			UpdatedAt: u.UpdatedAt,
		}
		if u.DisabledAt != nil {
			summary.DisabledAt = u.DisabledAt
			if u.DisabledByUserID != nil {
				// A missing name is left empty, as the per-row lookup did:
				// the admin's own row may have been pruned, and that is not
				// a reason to fail the directory.
				summary.DisabledByUsername = disablerNames[*u.DisabledByUserID]
			}
		}
		summaries[i] = summary
	}

	respondData(g, webtypes.AdminUsersListResponse{
		Users:      summaries,
		Total:      total,
		NextCursor: next,
	})
}

// getUserHandler handles GET /api/admin/users/:id: returns detailed identity
// and enrollment/certificate information for one user.
//
// @Summary     Get user details (auditor-only)
// @Description Returns full identity details, disable state, and counts of
// @Description certificates and service enrollments for one user.
// @Tags        admin
// @Produce     json
// @Param       id path string true "User ID"
// @Success     200 {object} webtypes.AdminUserDetail "User details"
// @Failure     401 {object} openapidoc.ErrorEnvelope "Not authenticated"
// @Failure     403 {object} openapidoc.ErrorEnvelope "Not authorized as auditor"
// @Failure     404 {object} openapidoc.ErrorEnvelope "User not found"
// @Security    sessionCookie
// @Router      /api/admin/users/{id} [get]
func (a *adminController) getUserHandler(g *gin.Context) {
	id := g.Param("id")
	if id == "" {
		handleError(g, fmt.Errorf("user ID is required"))
		return
	}

	// Recorded after the lookup below rather than here, so a 404 does not
	// leave a view event for a user that does not exist.
	var user model.User
	if err := a.db.WithContext(g.Request.Context()).
		Where("id = ?", id).
		First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			handleError(g, &errorresponses.NotFoundError{Resource: fmt.Sprintf("user %q", id)})
			return
		}
		handleError(g, fmt.Errorf("failed to get user: %w", err))
		return
	}

	a.auditRecord(g, service.AuditEvent{
		Action: service.AuditAdminUserViewed,
		Actor:  a.auditActor(g),
		Target: service.AuditSubjectFromUser(&user),
	})

	otherAccounts := decodeStringList(user.OtherAccounts)
	serviceAccounts := decodeStringList(user.ServiceAccounts)
	extraFields := decodeStringMap(user.ExtraFields)

	certCount, enrollmentCount, err := a.userCounts(g.Request.Context(), id)
	if err != nil {
		handleError(g, err)
		return
	}

	groups, directory, preferences, err := a.userStoredRecord(g, id)
	if err != nil {
		handleError(g, err)
		return
	}

	detail := webtypes.AdminUserDetail{
		ID:       user.ID,
		Username: user.Username,
		Email:    user.Email,
		Subject:  user.Subject,
		Name:     user.DisplayName,
		// orEmpty, because these are declared validate:"required" on the wire
		// type and typed string[] in the generated TypeScript. A user whose
		// row carries no accounts decodes to a nil slice, which marshals as
		// null -- and null where an array was promised is what stopped the
		// detail page rendering at all.
		OtherAccounts:          orEmpty(otherAccounts),
		ServiceAccounts:        orEmpty(serviceAccounts),
		ExtraFields:            extraFields,
		CreatedAt:              user.CreatedAt,
		UpdatedAt:              user.UpdatedAt,
		ServiceEnrollmentCount: enrollmentCount,
		CertificateCount:       certCount,

		// Everything else the server has stored about this person. It is
		// what answers "why is this other person missing a group" without
		// capturing anything new: the group rows say what was seen and
		// when, and the directory row says whether their entry still
		// resolves.
		Groups:                  groups,
		DirectoryEnabled:        a.config.LDAP.Enabled,
		Directory:               directory,
		OIDCFields:              configuredOIDCFields(a.config.AuthConfig.Fields),
		NotificationPreferences: preferences,

		// Which of the OIDC values above the directory is currently
		// replacing. Empty whenever directory is nil, since a frozen or
		// absent directory record overrides nothing.
		DirectoryOverrides: directoryOverrides(directory, otherAccounts, serviceAccounts, extraFields, user.DisplayName),
	}

	if user.DisabledAt != nil {
		detail.DisabledAt = user.DisabledAt
		detail.DisabledReason = user.DisabledReason
		if user.DisabledSource != nil {
			detail.DisabledSource = string(*user.DisabledSource)
		}
		if user.DisabledByUserID != nil {
			detail.DisabledByUserID = user.DisabledByUserID
			// Look up the admin that disabled this user
			var admin model.User
			if err := a.db.WithContext(g.Request.Context()).
				Select("username").
				Where("id = ?", *user.DisabledByUserID).
				First(&admin).Error; err == nil {
				detail.DisabledByUsername = &admin.Username
			}
		}
	}

	respondData(g, detail)
}

// disableUserHandler handles PATCH /api/admin/users/:id/disable: disables a
// user, preventing authentication.
//
// Service enrollments are deliberately untouched. They belong to their
// service accounts rather than to the person who approved them (see
// https://mnestor.github.io/ssoossh/concepts/service-certificates/), so
// the unattended jobs behind them keep running and the account's other
// holders keep control of them.
//
// @Summary     Disable a user (admin or SOC)
// @Description Marks a user as disabled, preventing authentication. Service
// @Description enrollments they approved are unaffected. The operation is
// @Description idempotent. A caller cannot disable their own account.
// @Tags        admin
// @Produce     json
// @Param       id path string true "User ID"
// @Param       request body webtypes.DisableUserRequestBody true "Disable reason (required)"
// @Success     200 {object} webtypes.DisableUserConsequences "Consequences of disabling"
// @Failure     401 {object} openapidoc.ErrorEnvelope "Not authenticated"
// @Failure     403 {object} openapidoc.ErrorEnvelope "Not authorized as admin or SOC, or the target is the caller's own account"
// @Failure     404 {object} openapidoc.ErrorEnvelope "User not found"
// @Security    sessionCookie
// @Router      /api/admin/users/{id}/disable [patch]
func (a *adminController) disableUserHandler(g *gin.Context) {
	id := g.Param("id")
	if id == "" {
		handleError(g, fmt.Errorf("user ID is required"))
		return
	}

	// Get current user to record who disabled this one
	currentIdentity, ok := middleware.Identity(g)
	if !ok {
		handleError(g, &errorresponses.UnauthorizedError{})
		return
	}

	// Look up the current user's row from the subject. The identifying
	// columns come along so a refused self-disable can snapshot the account
	// as its audit target without a second query.
	var currentUser model.User
	if err := a.db.WithContext(g.Request.Context()).
		Select("id", "subject", "username", "email").
		Where("subject = ?", currentIdentity.Subject).
		First(&currentUser).Error; err != nil {
		handleError(g, fmt.Errorf("failed to look up current user: %w", err))
		return
	}

	// Refused before the body is read and before any write to the user row:
	// disabling yourself ends your own session, and recovery needs another
	// admin to re-enable you. The attempt is recorded as its own audit
	// action so it shows on the account's timeline.
	if currentUser.ID == id {
		slog.Warn("refused a self-disable", "user_id", id)
		a.recordRefusedSelfDisable(g, currentIdentity, &currentUser)
		handleError(g, &errorresponses.ForbiddenError{Reason: "You can't disable your own account. Ask another admin."})
		return
	}

	// The body is optional, so an absent one is not an error.
	//
	// ShouldBindJSON, not BindJSON: the latter is MustBindWith, which writes
	// a 400 and aborts BEFORE returning the error. Ignoring the returned
	// error therefore does not undo anything -- the status is already set,
	// and the handler goes on to write its success payload underneath it,
	// producing a 400 whose body says {"error": null}. That is exactly what
	// the browser saw, and why the page never showed the user as disabled.
	var req webtypes.DisableUserRequestBody
	if err := g.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		handleError(g, &errorresponses.InvalidRequestError{Reason: "invalid request body"})
		return
	}

	// The API already accepted a reason and silently discarded it. It is
	// now required and persisted: the next admin opening this account needs
	// to learn why it was disabled, and an optional field does not get
	// filled.
	reason, err := service.ValidateAuditReason(service.AuditUserDisabled, req.Reason)
	if err != nil {
		handleError(g, &errorresponses.InvalidRequestError{Reason: err.Error()})
		return
	}

	now := time.Now()

	// The target is snapshotted before the update so the audit event
	// records the account as it stood when the action was taken.
	var target model.User
	if err := a.db.WithContext(g.Request.Context()).First(&target, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			handleError(g, &errorresponses.NotFoundError{Resource: fmt.Sprintf("user %q", id)})
			return
		}
		handleError(g, fmt.Errorf("failed to look up the user being disabled: %w", err))
		return
	}

	actor := a.auditActor(g)
	auditEvent := service.AuditEvent{
		Action:     service.AuditUserDisabled,
		Actor:      actor,
		Target:     service.AuditSubjectFromUser(&target),
		Reason:     reason,
		OccurredAt: now,
	}

	// The disable and its audit row commit together: a containment action
	// without a record of who took it and why is the one outcome this
	// exists to prevent.
	//
	// disabled_source is always written, over whatever was there: the
	// directory sync clears a disable whose source is ldap_sync, so leaving
	// a stale one in place (from an earlier automatic disable, or one this
	// disable lands on top of) would let the sync undo this one.
	err = a.db.WithContext(g.Request.Context()).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.User{}).
			Where("id = ?", id).
			Updates(map[string]any{
				"disabled_at":         now,
				"disabled_by_user_id": currentUser.ID,
				"disabled_reason":     reason,
				"disabled_source":     a.disableSource(currentIdentity.Groups),
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return &errorresponses.NotFoundError{Resource: fmt.Sprintf("user %q", id)}
		}
		if a.audit == nil {
			return nil
		}
		return a.audit.RecordTx(tx, auditEvent)
	})
	if err != nil {
		handleError(g, err)
		return
	}

	if a.audit != nil {
		a.audit.LogOnly(auditEvent)
	}

	// The disable is already committed, so a failure to count cannot fail
	// the request — that would report an error for a write that succeeded.
	// It is logged instead of silently reported as zero.
	enrollmentCount, err := countActiveEnrollments(a.db.WithContext(g.Request.Context()), id)
	if err != nil {
		slog.Error("failed to count the enrollments this user approved; reporting the disable without it",
			"user_id", id, "error", err)
	}

	respondData(g, webtypes.DisableUserConsequences{ServiceEnrollmentCount: enrollmentCount})
}

// recordRefusedSelfDisable writes the user.disable_refused audit row for an
// operator who named their own account, as both actor and target. Record,
// not RecordTx: there is no state change for the row to commit with. The
// address is the one gin resolved through http.trusted_proxies, never a
// forwarding header taken at face value, and no request header is copied
// in.
func (a *adminController) recordRefusedSelfDisable(g *gin.Context, identity *service.Identity, self *model.User) {
	if a.audit == nil {
		return
	}
	a.audit.Record(g.Request.Context(), service.AuditEvent{
		Action:     service.AuditUserDisableRefused,
		Actor:      service.AuditSubjectFromIdentity(identity, self.ID),
		Target:     service.AuditSubjectFromUser(self),
		Reason:     "an operator cannot disable their own account",
		Detail:     map[string]any{"source_ip": g.ClientIP()},
		OccurredAt: time.Now(),
	})
}

// disableSource names the role a disable is taken under: admin when the
// caller holds the admin group, SOC otherwise. The disable route admits
// only those two, so a caller who is not an admin reached it as SOC.
func (a *adminController) disableSource(groups []string) model.DisabledSource {
	if a.config.Admin.GrantsAdmin(groups) {
		return model.DisabledSourceAdmin
	}
	return model.DisabledSourceSOC
}

// enableUserHandler handles PATCH /api/admin/users/:id/enable: re-enables a
// user after disabling. Already-expired enrollments are not un-expired.
// SOC holds it alongside the disable, so whoever can contain an account
// can release it, whatever disabled it (admin, SOC or the directory sync).
//
// @Summary     Re-enable a user (admin or SOC)
// @Description Re-enables a previously disabled user, whichever role or
// @Description directory sync disabled it. The operation is idempotent.
// @Description Note: service enrollments that have already expired are not
// @Description un-expired; the user must request new enrollments.
// @Tags        admin
// @Produce     json
// @Param       id path string true "User ID"
// @Param       request body webtypes.ReEnableUserRequestBody true "Re-enable reason (required)"
// @Success     200 {object} gin.H "User re-enabled"
// @Failure     401 {object} openapidoc.ErrorEnvelope "Not authenticated"
// @Failure     403 {object} openapidoc.ErrorEnvelope "Not authorized as admin or SOC"
// @Failure     404 {object} openapidoc.ErrorEnvelope "User not found"
// @Security    sessionCookie
// @Router      /api/admin/users/{id}/enable [patch]
func (a *adminController) enableUserHandler(g *gin.Context) {
	id := g.Param("id")
	if id == "" {
		handleError(g, fmt.Errorf("user ID is required"))
		return
	}

	// The caller is required, as on the disable: a restore with no actor on
	// its audit row is exactly what the required reason exists to prevent.
	// The route's middleware already demands a session, so this only fails
	// closed if that wiring ever changes.
	if identity, ok := middleware.Identity(g); !ok || identity == nil {
		handleError(g, &errorresponses.UnauthorizedError{})
		return
	}

	var req webtypes.ReEnableUserRequestBody
	if err := g.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		handleError(g, &errorresponses.InvalidRequestError{Reason: "invalid request body"})
		return
	}

	// Required for the same reason the disable reason is: "cleared with
	// security, SEC-1234" is as valuable to the person after this one.
	reason, err := service.ValidateAuditReason(service.AuditUserEnabled, req.Reason)
	if err != nil {
		handleError(g, &errorresponses.InvalidRequestError{Reason: err.Error()})
		return
	}

	// Snapshotted while still disabled, so the event records why it had
	// been disabled alongside why it is being restored.
	var target model.User
	if err := a.db.WithContext(g.Request.Context()).First(&target, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			handleError(g, &errorresponses.NotFoundError{Resource: fmt.Sprintf("user %q", id)})
			return
		}
		handleError(g, fmt.Errorf("failed to look up the user being enabled: %w", err))
		return
	}

	auditEvent := service.AuditEvent{
		Action:     service.AuditUserEnabled,
		Actor:      a.auditActor(g),
		Target:     service.AuditSubjectFromUser(&target),
		Reason:     reason,
		OccurredAt: time.Now(),
		Detail:     map[string]any{"previous_disable_reason": target.DisabledReason},
	}

	// The source goes with the rest of the disable. Left behind, an
	// ldap_sync source would still be on the row when an operator next
	// disables this user, and the sync would read that disable as its own.
	err = a.db.WithContext(g.Request.Context()).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.User{}).
			Where("id = ?", id).
			Updates(map[string]any{
				"disabled_at":         nil,
				"disabled_by_user_id": nil,
				"disabled_reason":     "",
				"disabled_source":     nil,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return &errorresponses.NotFoundError{Resource: fmt.Sprintf("user %q", id)}
		}
		if a.audit == nil {
			return nil
		}
		return a.audit.RecordTx(tx, auditEvent)
	})
	if err != nil {
		handleError(g, err)
		return
	}

	if a.audit != nil {
		a.audit.LogOnly(auditEvent)
	}

	respondData(g, gin.H{"enabled": true})
}

// auditFeedHandler handles GET /api/admin/audit: the recent-activity feed,
// optionally narrowed to one action and one observed source address.
//
// @Summary     View the recent audit event feed (auditor-only)
// @Description Returns the administrative audit stream newest first,
// @Description optionally filtered to one action, one source address, or
// @Description both. Both filters are exact matches. The source address is
// @Description the one the server observed for the client the event is
// @Description about (detail.source_ip), never the approver's address and
// @Description never one the client reported. The database copy is a bounded
// @Description cache of recent events; the shipped audit log is the archive,
// @Description and any other search happens there.
// @Description Uses cursor-based pagination (not offset): pass the previous
// @Description page's next_cursor as after.
// @Tags        admin
// @Produce     json
// @Param       after query string false "Audit event ID to start after (cursor): the previous page's next_cursor"
// @Param       limit query int false "Page size (default 25, max 100)" example(25)
// @Param       action query string false "Only events of this audit action; must be in the taxonomy" example(cert.request_refused_network)
// @Param       source_ip query string false "Only events whose observed source is this IP address" example(192.0.2.10)
// @Success     200 {object} webtypes.AuditEventsResponse "Audit events"
// @Failure     400 {object} openapidoc.ErrorEnvelope "Invalid paging parameters, an after that names no audit event, offset, an unknown action, or a source_ip that is not an IP address"
// @Failure     401 {object} openapidoc.ErrorEnvelope "Not authenticated"
// @Failure     403 {object} openapidoc.ErrorEnvelope "Not authorized as auditor"
// @Security    sessionCookie
// @Router      /api/admin/audit [get]
func (a *adminController) auditFeedHandler(g *gin.Context) {
	query := g.Request.URL.Query()
	params, err := paging.Parse(query)
	if err != nil {
		handleError(g, err)
		return
	}
	filter, err := service.ParseAuditFilter(query.Get("action"), query.Get("source_ip"))
	if err != nil {
		handleError(g, err)
		return
	}
	if a.audit == nil {
		respondData(g, webtypes.AuditEventsResponse{Events: []webtypes.AuditEventResponse{}})
		return
	}

	page, err := a.audit.ListRecent(g.Request.Context(), filter, params.After, params.Limit)
	if err != nil {
		handleError(g, err)
		return
	}

	// One event per visit to the feed, not one per event displayed, which
	// settles the recursion question. The filters are the search
	// parameters the taxonomy asks a list view to record. The address goes
	// under filter_source_ip, never source_ip: that key is reserved for an
	// address the server observed (see service.AuditEvent.Detail). The
	// cursor is recorded only past the first page, where there is one.
	detail := map[string]any{"scope": "feed", "limit": params.Limit}
	if params.After != "" {
		detail["after"] = params.After
	}
	if filter.Action != "" {
		detail["filter_action"] = string(filter.Action)
	}
	if filter.SourceIP != "" {
		detail["filter_source_ip"] = filter.SourceIP
	}
	a.auditRecord(g, service.AuditEvent{
		Action: service.AuditAdminAuditViewed,
		Actor:  a.auditActor(g),
		Detail: detail,
	})

	respondData(g, auditPageResponse(page))
}

// userAuditHandler handles GET /api/admin/users/:id/audit: one user's
// timeline, as both actor and target.
//
// @Summary     View a user's audit timeline (auditor-only)
// @Description Returns the audit events where this user is the actor or the
// @Description target, newest first. One row serves both sides: a disable
// @Description shows on the analyst's history and on the disabled account's
// @Description page. Uses cursor-based pagination (not offset).
// @Tags        admin
// @Produce     json
// @Param       id path string true "User ID"
// @Param       after query string false "Audit event ID to start after (cursor): the previous page's next_cursor; must be on this user's timeline"
// @Param       limit query int false "Page size (default 25, max 100)" example(25)
// @Success     200 {object} webtypes.AuditEventsResponse "Audit events"
// @Failure     400 {object} openapidoc.ErrorEnvelope "Invalid paging parameters, an after that names no event on this timeline, or offset"
// @Failure     401 {object} openapidoc.ErrorEnvelope "Not authenticated"
// @Failure     403 {object} openapidoc.ErrorEnvelope "Not authorized as auditor"
// @Security    sessionCookie
// @Router      /api/admin/users/{id}/audit [get]
func (a *adminController) userAuditHandler(g *gin.Context) {
	id := g.Param("id")
	if id == "" {
		handleError(g, fmt.Errorf("user ID is required"))
		return
	}
	params, err := paging.Parse(g.Request.URL.Query())
	if err != nil {
		handleError(g, err)
		return
	}
	if a.audit == nil {
		respondData(g, webtypes.AuditEventsResponse{Events: []webtypes.AuditEventResponse{}})
		return
	}

	page, err := a.audit.ListForUser(g.Request.Context(), id, params.After, params.Limit)
	if err != nil {
		handleError(g, err)
		return
	}

	a.auditRecord(g, service.AuditEvent{
		Action: service.AuditAdminAuditViewed,
		Actor:  a.auditActor(g),
		Target: &service.AuditSubject{UserID: id},
		Detail: map[string]any{"scope": "user_timeline"},
	})

	respondData(g, auditPageResponse(page))
}

// auditPageResponse converts a service page into the wire shape. The
// payload is passed through as already-decoded JSON rather than re-typed
// field by field, so a new action's detail reaches the UI without a wire
// type change.
func auditPageResponse(page *service.AuditPage) webtypes.AuditEventsResponse {
	out := webtypes.AuditEventsResponse{
		Events:     make([]webtypes.AuditEventResponse, 0, len(page.Events)),
		Total:      page.Total,
		NextCursor: page.NextCursor,
	}
	for _, e := range page.Events {
		out.Events = append(out.Events, webtypes.AuditEventResponse{
			ID:        e.ID,
			CreatedAt: e.CreatedAt,
			Action:    string(e.Event.Action),
			Actor:     auditSubjectResponse(e.Event.Actor),
			Target:    auditSubjectResponse(e.Event.Target),
			System:    e.Event.System,
			Reason:    e.Event.Reason,
			Detail:    e.Event.Detail,
		})
	}
	return out
}

// auditSubjectResponse converts an identity snapshot for the wire.
func auditSubjectResponse(s *service.AuditSubject) *webtypes.AuditSubjectResponse {
	if s == nil {
		return nil
	}
	return &webtypes.AuditSubjectResponse{
		UserID:   s.UserID,
		Subject:  s.Subject,
		Username: s.Username,
		Email:    s.Email,
		Groups:   s.Groups,
	}
}

// certificateHistoryHandler handles GET /api/admin/certificates/history: returns
// cross-user certificate history for auditor review.
//
// @Summary     View certificate history across all users (auditor-only)
// @Description Returns issued certificates across all users, useful for audits,
// @Description incident review, and tracking "who issued this?". Supports
// @Description searching over key ID, principals, serial number, fingerprint, and owner
// @Description username/email, filtering by type and expiration status. Newest first, with
// @Description cursor-based pagination (not offset): pass the previous page's next_cursor as after.
// @Tags        admin
// @Produce     json
// @Param       after query string false "Certificate ID to start after (cursor): the previous page's next_cursor"
// @Param       limit query int false "Number of results (default 25, max 100)" example(25)
// @Param       q query string false "Search term (max 200 chars)" example(alice)
// @Param       type query string false "Filter by certificate type (user/service/pam/console)" example(user)
// @Param       status query string false "Filter by expiration (live/expired)" example(live)
// @Success     200 {object} openapidoc.CertificateListAdminEnvelope "Certificates, newest first, with the total and the cursor for the next page"
// @Failure     400 {object} openapidoc.ErrorEnvelope "Invalid parameters, an after that names no certificate, or offset"
// @Failure     401 {object} openapidoc.ErrorEnvelope "Not authenticated"
// @Failure     403 {object} openapidoc.ErrorEnvelope "Not authorized as auditor"
// @Security    sessionCookie
// @Router      /api/admin/certificates/history [get]
func (a *adminController) certificateHistoryHandler(g *gin.Context) {
	// Parse pagination and search parameters.
	params, err := paging.Parse(g.Request.URL.Query())
	if err != nil {
		handleError(g, err)
		return
	}

	// Parse certificate type filter (optional).
	certTypeFilter := g.Query("type")
	statusFilter := g.Query("status")

	// Build the query: select certificates with their owner's username/email
	// and the PAM service the request reported, which a PAM row names
	// ("sudo (reported)"). A request has at most one decision (UNIQUE on
	// certificate_request_id), so the decision join cannot repeat a row;
	// LEFT, so a certificate with no decision still lists.
	query := a.db.WithContext(g.Request.Context()).
		Model(&model.Certificate{}).
		Select(`certificates.id, certificates.type, certificates.serial_number,
			certificates.key_id, certificates.principals, certificates.public_key_fingerprint,
			certificates.issued_at, certificates.expires_at, certificates.user_id,
			users.username, users.email,
			certificate_request_decisions.pam_service AS reported_pam_service`).
		Joins("LEFT JOIN users ON certificates.user_id = users.id").
		Joins("LEFT JOIN certificate_request_decisions ON certificate_request_decisions.certificate_request_id = certificates.certificate_request_id")

	// Apply search filter across key ID, principals, serial, fingerprint, username, email.
	if params.Query != "" {
		whereClause, args := paging.Filter(params.Query,
			"certificates.key_id",
			"certificates.principals",
			"certificates.public_key_fingerprint",
			"users.username",
			"users.email",
			"CAST(certificates.serial_number AS TEXT)",
		)
		if whereClause != "" {
			query = query.Where(whereClause, args...)
		}
	}

	// Apply type filter (optional).
	if certTypeFilter != "" {
		query = query.Where("certificates.type = ?", certTypeFilter)
	}

	// Apply status filter (optional): live=not expired, expired=expired.
	now := time.Now()
	switch statusFilter {
	case "live":
		query = query.Where("certificates.expires_at > ?", now)
	case "expired":
		query = query.Where("certificates.expires_at <= ?", now)
	}

	// Count total matching rows before paging.
	total, err := paging.Count(query.Session(&gorm.Session{}))
	if err != nil {
		handleError(g, err)
		return
	}

	// Resume after the cursor's place in the (issued_at DESC, id DESC)
	// order. Only its position is read, so it need not match the filters.
	if params.After != "" {
		var cursor model.Certificate
		err := a.db.WithContext(g.Request.Context()).Select("id", "issued_at").
			Where("id = ?", params.After).Take(&cursor).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			handleError(g, paging.UnknownCursor())
			return
		}
		if err != nil {
			handleError(g, fmt.Errorf("failed to look up the certificate cursor: %w", err))
			return
		}
		where, args := paging.SeekBefore("certificates.issued_at", "certificates.id", cursor.IssuedAt, cursor.ID)
		query = query.Where(where, args...)
	}

	// Deterministic ordering, with the id as the tiebreaker the seek above
	// relies on. One extra row says whether a next page exists.
	query = query.Order("certificates.issued_at DESC, certificates.id DESC").Limit(params.Limit + 1)

	// Fetch the results.
	type certRow struct {
		ID                   string
		Type                 model.CertificateType
		SerialNumber         uint64
		KeyID                string
		Principals           string
		PublicKeyFingerprint string
		IssuedAt             time.Time
		ExpiresAt            time.Time
		UserID               *string
		Username             *string
		Email                *string
		ReportedPAMService   *string `gorm:"column:reported_pam_service"`
	}

	var rows []certRow
	if err := query.Scan(&rows).Error; err != nil {
		handleError(g, err)
		return
	}
	rows, next := paging.Trim(rows, params.Limit, func(r certRow) string { return r.ID })

	// Convert to response format.
	certs := make([]webtypes.CertificateResponse, 0, len(rows))
	for _, r := range rows {
		cert := webtypes.CertificateResponse{
			ID:           r.ID,
			Type:         r.Type,
			SerialNumber: r.SerialNumber,
			KeyID:        r.KeyID,
			Principals:   r.Principals,
			Fingerprint:  r.PublicKeyFingerprint,
			IssuedAt:     r.IssuedAt,
			ExpiresAt:    r.ExpiresAt,
		}
		if r.ReportedPAMService != nil {
			cert.ReportedService = *r.ReportedPAMService
		}
		certs = append(certs, cert)
	}

	resp := webtypes.CertificateListAdminResponse{
		Certificates: certs,
		Total:        total,
		NextCursor:   next,
	}

	respondData(g, resp)
}

// countActiveEnrollments counts the live (not yet expired) service
// enrollments a user *approved*. Deliberately keyed on user_id, which is
// provenance rather than ownership — the codes belong to their service
// accounts (see
// https://mnestor.github.io/ssoossh/concepts/service-certificates/), so
// this answers "what did this person create", not "what would disabling
// them take away".
//
// The error is returned rather than folded into a zero so each caller can
// decide what a missing count means to it.
func countActiveEnrollments(db *gorm.DB, userID string) (int, error) {
	var count int64
	if err := db.Model(&model.Enrollment{}).
		Where("user_id = ? AND expires_at > ?", userID, time.Now()).
		Count(&count).Error; err != nil {
		return 0, err
	}
	return int(count), nil
}

// decodeStringList reads one of the JSON-in-TEXT account columns. A row that
// cannot be decoded yields an empty list rather than an error: these columns
// are populated from OIDC claims at login, and one malformed value is not a
// reason to refuse to show the account at all.
func decodeStringList(encoded string) []string {
	var out []string
	if encoded == "" {
		return out
	}
	if err := json.Unmarshal([]byte(encoded), &out); err != nil {
		return []string{}
	}
	return out
}

// decodeStringMap is decodeStringList for the extra-claims column, which is a
// JSON object rather than an array.
func decodeStringMap(encoded string) map[string]any {
	out := make(map[string]any)
	if encoded == "" || encoded == "{}" {
		return out
	}
	if err := json.Unmarshal([]byte(encoded), &out); err != nil {
		return make(map[string]any)
	}
	return out
}

// userCounts returns how many certificates a user holds and how many active
// service enrollments they have.
//
// Both are part of the detail response, so a failure to run either is
// returned rather than rendered: zero certificates and "the database did not
// say" look identical on the page but are different facts about an account,
// and only one of them is safe to act on.
func (a *adminController) userCounts(ctx context.Context, userID string) (certificates int, enrollments int, err error) {
	var certCount int64
	if err := a.db.WithContext(ctx).
		Model(&model.Certificate{}).
		Where("user_id = ?", userID).
		Count(&certCount).Error; err != nil {
		return 0, 0, fmt.Errorf("failed to count the user's certificates: %w", err)
	}

	enrollmentCount, err := countActiveEnrollments(a.db.WithContext(ctx), userID)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to count the user's active enrollments: %w", err)
	}

	return int(certCount), enrollmentCount, nil
}

// disablerIDs collects the distinct users named as having disabled someone
// on this page.
func disablerIDs(users []model.User) []string {
	seen := make(map[string]bool)
	var ids []string
	for _, u := range users {
		if u.DisabledAt == nil || u.DisabledByUserID == nil {
			continue
		}
		if id := *u.DisabledByUserID; !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

// lookupUsernames resolves ids to usernames in a single query. An id with no
// surviving row is simply absent from the result.
func (a *adminController) lookupUsernames(ctx context.Context, ids []string) (map[string]string, error) {
	names := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return names, nil
	}

	var rows []model.User
	if err := a.db.WithContext(ctx).
		Select("id", "username").
		Where("id IN ?", ids).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		names[r.ID] = r.Username
	}
	return names, nil
}

// adminEnrollmentModel is a minimal GORM model used for admin operations on enrollments.
type adminEnrollmentModel struct {
	ID        string    `gorm:"column:id"`
	ExpiresAt time.Time `gorm:"column:expires_at"`
}

// TableName specifies the database table name.
func (adminEnrollmentModel) TableName() string {
	return "enrollments"
}

// listEnrollmentsHandler handles GET /api/admin/enrollments: paged, searchable
// list of all enrollments across users, auditor-scoped.
//
// @Summary     List all service enrollments (auditor-only)
// @Description Returns a paged list of all service enrollments across users, searchable
// @Description by approver name, principals, key ID, or request ID. Visible to auditors.
// @Description Newest first, with cursor-based pagination (not offset): pass the previous
// @Description page's next_cursor as after.
// @Tags        admin
// @Produce     json
// @Param       after query string false "Enrollment ID to start after (cursor): the previous page's next_cursor"
// @Param       limit query int false "Page size (default 25, max 100)" example(25)
// @Param       q query string false "Search query (max 200 chars)" example("alice")
// @Success     200 {object} webtypes.AdminEnrollmentsResponse "Paged enrollment list"
// @Failure     400 {object} openapidoc.ErrorEnvelope "Invalid paging/search parameters, an after that names no enrollment, or offset"
// @Failure     401 {object} openapidoc.ErrorEnvelope "Not authenticated"
// @Failure     403 {object} openapidoc.ErrorEnvelope "Not authorized as auditor"
// @Security    sessionCookie
// @Router      /api/admin/enrollments [get]
func (a *adminController) listEnrollmentsHandler(g *gin.Context) {
	identity, ok := middleware.Identity(g)
	if !ok {
		handleError(g, &errorresponses.UnauthorizedError{})
		return
	}

	params, err := paging.Parse(g.Request.URL.Query())
	if err != nil {
		handleError(g, err)
		return
	}

	list, err := a.enrollmentService.ListForAdmin(g.Request.Context(), identity,
		service.AdminListParams{Limit: params.Limit, After: params.After, Query: params.Query})
	if err != nil {
		handleError(g, err)
		return
	}

	// Convert to web types
	enrollments := make([]webtypes.AdminEnrollmentResponse, 0, len(list.Enrollments))
	for _, row := range list.Enrollments {
		resp := webtypes.AdminEnrollmentResponse{
			ID:                   row.Enrollment.ID,
			ServiceAccount:       row.Enrollment.ServiceAccount,
			ApprovedByUsername:   row.Approver.Username,
			ApprovedByEmail:      row.Approver.Email,
			Principals:           row.Principals,
			KeyID:                row.Enrollment.KeyID,
			PublicKeyFingerprint: row.Fingerprint,
			Options:              newCertificateOptionsResponse(row.Options),
			CreatedAt:            row.Enrollment.CreatedAt,
			ExpiresAt:            row.Enrollment.ExpiresAt,
			RetrievalCount:       row.RetrievalCount,
			LastRetrievedAt:      row.LastRetrievedAt,
			NotificationEmail:    row.Enrollment.NotificationEmail,
			RetrievalNetworks:    nilIfEmpty(service.RetrievalNetworksOf(row.Enrollment)),
		}
		if row.Enrollment.RedeemedAt != nil {
			resp.FirstRedeemedAt = row.Enrollment.RedeemedAt
		}
		if row.Enrollment.CertificateDurationSeconds != nil {
			certSecs := int(*row.Enrollment.CertificateDurationSeconds)
			resp.CertificateValidSeconds = &certSecs
		}
		enrollments = append(enrollments, resp)
	}

	respondData(g, webtypes.AdminEnrollmentsResponse{
		Enrollments: enrollments,
		Total:       list.Total,
		NextCursor:  list.NextCursor,
	})
}

// getEnrollmentDetailHandler handles GET /api/admin/enrollments/:id: full
// enrollment details including retrieval log, auditor-scoped.
//
// @Summary     Get enrollment details (auditor-only)
// @Description Returns full details of one enrollment including its retrieval log
// @Description and any historical reassignments. Visible to auditors and to
// @Description holders of the enrollment's service account.
// @Tags        admin
// @Produce     json
// @Param       id path string true "Enrollment ID"
// @Success     200 {object} gin.H "Full enrollment details"
// @Failure     401 {object} openapidoc.ErrorEnvelope "Not authenticated"
// @Failure     403 {object} openapidoc.ErrorEnvelope "Not authorized"
// @Failure     404 {object} openapidoc.ErrorEnvelope "Enrollment not found"
// @Security    sessionCookie
// @Router      /api/admin/enrollments/{id} [get]
func (a *adminController) getEnrollmentDetailHandler(g *gin.Context) {
	identity, ok := middleware.Identity(g)
	if !ok {
		handleError(g, &errorresponses.UnauthorizedError{})
		return
	}

	detail, err := a.enrollmentService.GetEnrollmentDetail(g.Request.Context(),
		g.Param("id"), identity)
	if err != nil {
		handleError(g, err)
		return
	}

	// Detail views are audited; list views are not — a row per page of a
	// directory listing says nothing.
	a.auditRecord(g, service.AuditEvent{
		Action: service.AuditAdminEnrollmentViewed,
		Actor:  a.auditActor(g),
		Detail: map[string]any{"enrollment_id": g.Param("id")},
	})

	// Build retrievals response
	retrievals := make([]webtypes.EnrollmentRetrievalResponse, 0, len(detail.Retrievals.Retrievals))
	for _, r := range detail.Retrievals.Retrievals {
		retrievals = append(retrievals, newEnrollmentRetrievalResponse(r))
	}

	resp := webtypes.AdminEnrollmentResponse{
		ID:                   detail.Enrollment.ID,
		ServiceAccount:       detail.Enrollment.ServiceAccount,
		ApprovedByUsername:   detail.Approver.Username,
		ApprovedByEmail:      detail.Approver.Email,
		Principals:           detail.Principals,
		KeyID:                detail.Enrollment.KeyID,
		PublicKeyFingerprint: detail.Fingerprint,
		Options:              newCertificateOptionsResponse(detail.Options),
		CreatedAt:            detail.Enrollment.CreatedAt,
		ExpiresAt:            detail.Enrollment.ExpiresAt,
		RetrievalCount:       detail.Retrievals.Total,
		NotificationEmail:    detail.Enrollment.NotificationEmail,
		RetrievalNetworks:    nilIfEmpty(service.RetrievalNetworksOf(detail.Enrollment)),
	}
	if detail.Enrollment.RedeemedAt != nil {
		resp.FirstRedeemedAt = detail.Enrollment.RedeemedAt
	}
	if detail.Enrollment.CertificateDurationSeconds != nil {
		certSecs := int(*detail.Enrollment.CertificateDurationSeconds)
		resp.CertificateValidSeconds = &certSecs
	}
	if len(detail.Retrievals.Retrievals) > 0 {
		resp.LastRetrievedAt = &detail.Retrievals.Retrievals[0].RetrievedAt
	}

	respondData(g, gin.H{
		"enrollment":      resp,
		"retrievals":      retrievals,
		"retrieval_total": detail.Retrievals.Total,
	})
}

// convertOptions converts a service.RequestedOptions to a webtypes.CertificateOptionsResponse.

// userStoredRecord reads the rest of what the server has stored about one
// user: their persisted group memberships, their directory bookkeeping row,
// and the notification choices they have made.
//
// Three reads rather than joins, because they answer independent questions
// and two of them are usually empty. None of it is new capture — every row
// here was already written by a login or a sync; it was simply not reachable
// from any screen.
func (a *adminController) userStoredRecord(g *gin.Context, userID string) (
	[]webtypes.AdminUserGroup, *webtypes.AdminUserDirectory, []webtypes.AdminUserNotificationPreference, error,
) {
	ctx := g.Request.Context()

	var groupRows []model.UserGroup
	if err := a.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("group_name ASC, source ASC").
		Find(&groupRows).Error; err != nil {
		return nil, nil, nil, fmt.Errorf("failed to read the user's group memberships: %w", err)
	}
	groups := make([]webtypes.AdminUserGroup, 0, len(groupRows))
	for _, row := range groupRows {
		groups = append(groups, webtypes.AdminUserGroup{
			Name:        row.GroupName,
			Source:      string(row.Source),
			FirstSeenAt: row.FirstSeenAt,
			LastSeenAt:  row.LastSeenAt,
		})
	}

	var prefRows []model.NotificationPreference
	if err := a.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("kind ASC").
		Find(&prefRows).Error; err != nil {
		return nil, nil, nil, fmt.Errorf("failed to read the user's notification preferences: %w", err)
	}
	preferences := notificationPreferenceRows(prefRows)

	// With the directory switched off, everything it wrote is frozen:
	// nothing refreshes the attributes, nothing re-reads the entry, and the
	// server itself stops acting on any of it — a live session falls back
	// to the OIDC values on its next request, and group fan-out drops the
	// directory rows (see service.NotificationService.GroupRecipients).
	//
	// So the rows are reported as what they now are, which is absent. They
	// are deliberately not deleted: switching the directory back on must
	// restore the record without waiting for a sync pass, and a frozen
	// snapshot is still worth having on disk. It is presenting it beside
	// live data, with nothing to tell them apart, that would let someone
	// grant access on a principal list that has not been true for months.
	if !a.config.LDAP.Enabled {
		return oidcOnly(groups), nil, preferences, nil
	}

	// No row means the user has never been enriched — they have not logged
	// in since the directory was switched on, or their entry has never
	// resolved. That is an answer, not an error.
	var ldapRow model.UserLDAP
	err := a.db.WithContext(ctx).First(&ldapRow, "user_id = ?", userID).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return groups, nil, preferences, nil
	case err != nil:
		return nil, nil, nil, fmt.Errorf("failed to read the user's directory record: %w", err)
	}

	// A malformed attributes column degrades to empty rather than failing
	// the page: the rest of the row — the DN, when the entry was last seen,
	// whether it is currently missing — is the part an operator came for.
	attributes := map[string][]string{}
	if ldapRow.Attributes != "" {
		if err := json.Unmarshal([]byte(ldapRow.Attributes), &attributes); err != nil {
			slog.Warn("failed to decode a user's stored directory attributes",
				slog.String("user_id", userID), slog.String("error", err.Error()))
			attributes = map[string][]string{}
		}
	}

	return groups, &webtypes.AdminUserDirectory{
		DirectoryID:       ldapRow.DirectoryID,
		DN:                ldapRow.DN,
		Attributes:        attributes,
		LastSeenAt:        ldapRow.LastSeenAt,
		LastSyncedAt:      ldapRow.LastSyncedAt,
		FirstMissingAt:    ldapRow.FirstMissingAt,
		ConsecutiveMisses: ldapRow.ConsecutiveMisses,
	}, preferences, nil
}

// oidcOnly drops the directory-sourced group rows, for the case where the
// directory is switched off and they are frozen where the last sync left
// them. The rows stay on disk; they simply stop being part of the answer.
func oidcOnly(groups []webtypes.AdminUserGroup) []webtypes.AdminUserGroup {
	out := make([]webtypes.AdminUserGroup, 0, len(groups))
	for _, group := range groups {
		if group.Source == string(model.GroupSourceOIDC) {
			out = append(out, group)
		}
	}
	return out
}

// directoryOverrides pairs each directory-supplied identity field with the
// OIDC value it replaced, so the detail page can show both sides and say
// which one the server acts on.
//
// Driven by what the directory actually stored rather than by what the
// configuration declares: a configured field that has never resolved
// overrides nothing, and reporting it as an override would send an operator
// looking for a directory value that does not exist. directory is nil
// whenever LDAP is off or the user has no row, and then nothing is
// overridden at all.
//
// Groups are excluded because they are not an override: the two sources
// persist side by side and the Groups list already names each row's source.
func directoryOverrides(
	directory *webtypes.AdminUserDirectory,
	otherAccounts, serviceAccounts []string,
	extraFields map[string]any,
	displayName string,
) []webtypes.AdminUserOverride {
	out := []webtypes.AdminUserOverride{}
	if directory == nil {
		return out
	}

	// oidcSide is what the users row holds for one destination, in the
	// list shape the wire type uses. The reserved names read their own
	// column; anything else is an extra field, whose stored value is
	// either a string or an array of them.
	oidcSide := func(field string) []string {
		switch field {
		case config.LDAPFieldOtherAccounts:
			return otherAccounts
		case config.LDAPFieldServiceAccounts:
			return serviceAccounts
		case config.LDAPFieldName:
			if displayName == "" {
				return nil
			}
			return []string{displayName}
		default:
			return extraFieldValues(extraFields[field])
		}
	}

	for _, field := range sortedKeys(directory.Attributes) {
		if field == config.LDAPFieldGroups {
			continue
		}
		out = append(out, webtypes.AdminUserOverride{
			Field:     field,
			OIDC:      orEmpty(oidcSide(field)),
			Effective: orEmpty(directory.Attributes[field]),
		})
	}
	return out
}

// configuredOIDCFields reports which identity destinations
// authentication.fields actually maps a claim onto.
//
// other_accounts and service_accounts default to empty, so the common
// deployment populates neither from OIDC. Without this the page had no way
// to tell that apart from a claim that was configured and arrived empty,
// and it described every directory value for those fields as overriding an
// OIDC value that was never asked for.
func configuredOIDCFields(fields config.OAuthFields) map[string]bool {
	out := map[string]bool{
		config.LDAPFieldOtherAccounts:   fields.OtherAccounts != "",
		config.LDAPFieldServiceAccounts: fields.ServiceAccounts != "",
		config.LDAPFieldName:            fields.Name != "",
	}
	for name, claim := range fields.Extra {
		out[name] = claim != ""
	}
	return out
}

// notificationPreferenceRows renders one user's notification standing: every
// registered kind a user can choose, in registry order, with the stored
// choice applied where there is one and the kind's default where there is
// not.
//
// Reporting the whole catalogue rather than the stored rows is what makes
// the section answer the question it is read for. Stored rows alone meant a
// user who has never opened the preferences page produced an empty list,
// which reads as "we send them nothing" and means the opposite; and a raw
// kind string beside "on" left the reader to guess what that kind is.
//
// A stored row whose kind is no longer registered is appended after the
// registered ones rather than dropped: the row is real, it is still on
// disk, and it comes back the moment a downgrade puts that kind back.
func notificationPreferenceRows(stored []model.NotificationPreference) []webtypes.AdminUserNotificationPreference {
	byKind := make(map[string]model.NotificationPreference, len(stored))
	for _, row := range stored {
		byKind[row.Kind] = row
	}

	definitions := notify.Definitions()
	out := make([]webtypes.AdminUserNotificationPreference, 0, len(definitions)+len(stored))
	for _, def := range definitions {
		if def.AlwaysSent {
			// Not a preference: nobody can turn it off, so listing it
			// beside the choices would report a setting that does not exist.
			continue
		}
		pref := webtypes.AdminUserNotificationPreference{
			Kind:        string(def.Kind),
			Title:       def.Title,
			Description: def.Description,
			Enabled:     def.DefaultEnabled,
			Default:     def.DefaultEnabled,
			Registered:  true,
		}
		if row, ok := byKind[string(def.Kind)]; ok {
			pref.Enabled = row.Enabled
			pref.Explicit = true
			updated := row.UpdatedAt
			pref.UpdatedAt = &updated
		}
		out = append(out, pref)
	}

	for _, row := range stored {
		if _, registered := notify.Lookup(notify.Kind(row.Kind)); registered {
			continue
		}
		updated := row.UpdatedAt
		out = append(out, webtypes.AdminUserNotificationPreference{
			Kind:      row.Kind,
			Enabled:   row.Enabled,
			Explicit:  true,
			UpdatedAt: &updated,
		})
	}
	return out
}

// sortedKeys gives map iteration a stable order, so the rendered list does
// not reshuffle between requests.
func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// extraFieldValues normalizes one stored extra field to a list. Extra
// fields keep the shape their claim arrived in — a string or an array of
// strings — and both read as a list here.
func extraFieldValues(value any) []string {
	switch v := value.(type) {
	case nil:
		return nil
	case string:
		if v == "" {
			return nil
		}
		return []string{v}
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		// not covered: extra fields are decoded from the users row, whose
		// values are only ever a string or an array of strings.
		return nil
	}
}
