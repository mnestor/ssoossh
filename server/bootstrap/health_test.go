package bootstrap

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mnestor/ssoossh/server/config"
	"github.com/mnestor/ssoossh/server/health"
	"github.com/mnestor/ssoossh/test/testdb"
)

// readyzOn sends GET /readyz through a router built with checker.
func readyzOn(t *testing.T, checker *health.Checker) *httptest.ResponseRecorder {
	t.Helper()

	a := newTestApp(t, &config.Config{})
	a.readiness = checker
	srv, err := a.initRouter()
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	// Load balancers probe by IP, so /readyz has to answer whatever the Host.
	req.Host = "203.0.113.9"
	srv.router.ServeHTTP(w, req)
	return w
}

func TestInitRouter_ShouldAnswerReadyzWhenEveryCheckPasses(t *testing.T) {
	t.Parallel()

	w := readyzOn(t, health.NewChecker(time.Second, health.Check{Name: "database", Run: func(context.Context) error { return nil }}))

	if w.Code != http.StatusOK {
		t.Errorf("got status %d, want %d", w.Code, http.StatusOK)
	}
}

func TestInitRouter_ShouldAnswer503OnReadyzWhenACheckFails(t *testing.T) {
	t.Parallel()

	w := readyzOn(t, health.NewChecker(time.Second, health.Check{Name: "database", Run: func(context.Context) error { return errors.New("db01:5432 refused") }}))

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("got status %d, want %d", w.Code, http.StatusServiceUnavailable)
	}
}

// The public listener is reachable by anyone, so it says whether the
// instance is ready and nothing about which dependency failed or why.
func TestInitRouter_ShouldNotNameTheFailingCheckOnThePublicReadyz(t *testing.T) {
	t.Parallel()

	w := readyzOn(t, health.NewChecker(time.Second, health.Check{Name: "database", Run: func(context.Context) error { return errors.New("db01:5432 refused") }}))

	body := w.Body.String()
	if strings.Contains(body, "database") || strings.Contains(body, "db01") {
		t.Errorf("got body %q, want no check names or errors", body)
	}
}

func TestReadinessChecks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mode    ServerMode
		backend string
		want    []string
	}{
		{name: "should check the database and CA key in full mode", mode: ServerModeFull, backend: config.PubSubBackendGoChannel, want: []string{"database", "ca_key"}},
		{name: "should also check NATS in full mode on a NATS backend", mode: ServerModeFull, backend: config.PubSubBackendNATS, want: []string{"database", "nats", "ca_key"}},
		{name: "should check the database and NATS in api mode", mode: ServerModeAPI, backend: config.PubSubBackendNATS, want: []string{"database", "nats"}},
		{name: "should check NATS and the CA key in sign mode", mode: SignerModeOnly, backend: config.PubSubBackendNATS, want: []string{"nats", "ca_key"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &config.Config{}
			c.Signer.PubSub.Backend = tt.backend
			a := &app{config: c}

			var got []string
			for _, check := range a.readinessChecks(tt.mode) {
				got = append(got, check.Name)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got checks %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDatabaseCheck_ShouldFailWhenTheDatabaseIsClosed(t *testing.T) {
	t.Parallel()

	db := testdb.New(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql.DB: %v", err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatalf("close the database: %v", err)
	}

	a := &app{config: &config.Config{}, db: db}
	if err := a.checkDatabase(context.Background()); err == nil {
		t.Error("got nil, want an error for a closed database")
	}
}

func TestDatabaseCheck_ShouldPassWhenTheDatabaseAnswers(t *testing.T) {
	t.Parallel()

	a := &app{config: &config.Config{}, db: testdb.New(t)}
	if err := a.checkDatabase(context.Background()); err != nil {
		t.Errorf("got %v, want nil", err)
	}
}
