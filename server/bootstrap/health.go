package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/italypaleale/go-kit/servicerunner"

	"github.com/mnestor/ssoossh/server/config"
	"github.com/mnestor/ssoossh/server/health"
	"github.com/mnestor/ssoossh/server/signer"
)

// caKeyCheckTTL is how long a CA key probe result is reused. Each probe is
// a real signature, on a token or HSM where one may take a second, so the
// result is shared by every prober for this long rather than taken per
// request.
const caKeyCheckTTL = 30 * time.Second

// readinessChecks lists what this mode needs in order to do its job:
// the database where requests are stored (full, api), the broker when
// signing jobs cross it (api, sign, and full on a NATS backend), and the
// CA key where signing happens (full, sign).
func (a *app) readinessChecks(mode ServerMode) []health.Check {
	var checks []health.Check
	if mode != SignerModeOnly {
		checks = append(checks, health.Check{Name: "database", Run: a.checkDatabase})
	}
	if a.config.Signer.PubSub.Backend == config.PubSubBackendNATS {
		checks = append(checks, health.Check{Name: "nats", Run: a.checkNATS})
	}
	if mode != ServerModeAPI {
		checks = append(checks, health.Check{Name: "ca_key", Run: health.Cached(caKeyCheckTTL, a.checkCAKey)})
	}
	return checks
}

// checkDatabase pings the database through the pool the server uses.
func (a *app) checkDatabase(ctx context.Context) error {
	sqlDB, err := a.db.DB()
	if err != nil {
		return fmt.Errorf("database handle: %w", err)
	}
	if err := sqlDB.PingContext(ctx); err != nil {
		return fmt.Errorf("database ping: %w", err)
	}
	return nil
}

// checkNATS reports the broker connections' state.
func (a *app) checkNATS(ctx context.Context) error {
	return a.pubSub.Check(ctx)
}

// checkCAKey proves the CA key signs, through the same source the signer
// uses.
func (a *app) checkCAKey(ctx context.Context) error {
	source, err := a.newCAKeySource()
	if err != nil {
		return fmt.Errorf("CA key source: %w", err)
	}
	return signer.Probe(ctx, source)
}

// initReadiness builds the checker for mode. It runs before the router is
// built, because the main listener's /readyz reads it too.
func (a *app) initReadiness(mode ServerMode) {
	a.readiness = health.NewChecker(a.config.Health.CheckTimeout, a.readinessChecks(mode)...)
}

// initHealthListener opens the health listener and returns the service
// that serves it, or nil when health.listen is empty. It binds here, during
// startup, so an address already in use stops the start with an error
// naming health.listen.
func (a *app) initHealthListener() (servicerunner.Service, error) {
	if a.config.Health.Listen == "" {
		return nil, nil
	}
	for _, w := range a.config.Health.Warnings() {
		slog.Warn(w.Msg, w.Attrs...)
	}
	ln, err := health.Listen(a.config.Health.ListenAddress())
	if err != nil {
		return nil, err
	}
	slog.Info("health listener started", "address", ln.Addr().String())
	handler := health.Handler(a.readiness)
	return func(ctx context.Context) error {
		return health.Serve(ctx, ln, handler)
	}, nil
}

// readyzHandler answers the readiness probe on the main listener, for a
// load balancer that has to stop sending requests to an instance that has
// lost its database or broker.
//
// It answers only ready or not. This listener is reachable by anyone,
// and which dependency failed, with its error, is for the operator: the
// health listener's /readyz carries that.
//
// @Summary     Readiness probe
// @Description 200 when this instance can serve requests: its database answers and,
// @Description on a NATS backend, both broker connections are up; in full mode its
// @Description CA key also signs. 503 otherwise. Registered ahead of the server-name
// @Description check, like /healthz. Which check failed is reported only on the local
// @Description health listener (health.listen).
// @Description
// @Description Like /healthz, it does not use the {data, error} envelope.
// @Produce     json
// @Success     200 {object} openapidoc.ReadyPayload "Ready"
// @Failure     503 {object} openapidoc.ReadyPayload "Not ready"
// @Router      /readyz [get]
func (a *app) readyzHandler(gc *gin.Context) {
	report := a.readiness.Ready(gc.Request.Context())
	status := "ready"
	if !report.Ready {
		status = "not ready"
	}
	gc.Header("Cache-Control", "no-store")
	gc.JSON(health.StatusCode(report), gin.H{"status": status})
}
