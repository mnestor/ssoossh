package health

// Test methodology: checks are plain functions, so each test builds a
// Checker from stubs that succeed, fail or block, and drives Ready, the
// HTTP handler or the cache directly. Nothing here needs a database,
// broker or key source.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// ok is a check that always passes.
func ok(context.Context) error { return nil }

// failing returns a check that always fails with msg.
func failing(msg string) CheckFunc {
	return func(context.Context) error { return errors.New(msg) }
}

// blocking returns a check that ignores its context and returns only when
// release is closed, as a hung PKCS#11 call does.
func blocking(release <-chan struct{}) CheckFunc {
	return func(context.Context) error {
		<-release
		return nil
	}
}

func TestReady(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		checks     []Check
		wantReady  bool
		wantChecks map[string]string
	}{
		{
			name:       "should be ready when there are no checks",
			wantReady:  true,
			wantChecks: map[string]string{},
		},
		{
			name:       "should be ready when every check passes",
			checks:     []Check{{Name: "database", Run: ok}, {Name: "nats", Run: ok}},
			wantReady:  true,
			wantChecks: map[string]string{"database": "ok", "nats": "ok"},
		},
		{
			name:       "should not be ready when one check fails",
			checks:     []Check{{Name: "database", Run: ok}, {Name: "nats", Run: failing("connection lost")}},
			wantReady:  false,
			wantChecks: map[string]string{"database": "ok", "nats": "connection lost"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			report := NewChecker(time.Second, tt.checks...).Ready(context.Background())

			if report.Ready != tt.wantReady {
				t.Errorf("got Ready %v, want %v", report.Ready, tt.wantReady)
			}
			if len(report.Checks) != len(tt.wantChecks) {
				t.Fatalf("got checks %v, want %v", report.Checks, tt.wantChecks)
			}
			for name, want := range tt.wantChecks {
				if got := report.Checks[name]; got != want {
					t.Errorf("check %q: got %q, want %q", name, got, want)
				}
			}
		})
	}
}

func TestReady_ShouldReportATimeoutWhenACheckIgnoresItsContext(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	defer close(release)
	checker := NewChecker(50*time.Millisecond, Check{Name: "ca_key", Run: blocking(release)})

	done := make(chan Report, 1)
	go func() { done <- checker.Ready(context.Background()) }()

	select {
	case report := <-done:
		if report.Ready {
			t.Error("got Ready true for a check that never returned")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Ready waited for a check that ignores its context")
	}
}

func TestHandler(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		path       string
		checks     []Check
		wantStatus int
	}{
		{
			name:       "should answer liveness while a check fails",
			path:       "/healthz",
			checks:     []Check{{Name: "nats", Run: failing("down")}},
			wantStatus: http.StatusOK,
		},
		{
			name:       "should answer 200 on readyz when every check passes",
			path:       "/readyz",
			checks:     []Check{{Name: "nats", Run: ok}},
			wantStatus: http.StatusOK,
		},
		{
			name:       "should answer 503 on readyz when a check fails",
			path:       "/readyz",
			checks:     []Check{{Name: "nats", Run: failing("down")}},
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "should answer 404 for any other path",
			path:       "/",
			wantStatus: http.StatusNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			Handler(NewChecker(time.Second, tt.checks...)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))

			if rec.Code != tt.wantStatus {
				t.Errorf("got status %d, want %d", rec.Code, tt.wantStatus)
			}
		})
	}
}

func TestHandler_ShouldNameTheFailingCheckOnReadyz(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	checker := NewChecker(time.Second, Check{Name: "nats", Run: failing("connection lost")})
	Handler(checker).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	var report Report
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("readyz body is not a report: %v\n%s", err, rec.Body.String())
	}
	if report.Checks["nats"] != "connection lost" {
		t.Errorf("got checks %v, want nats to carry its error", report.Checks)
	}
}

func TestHandler_ShouldRefuseMethodsOtherThanGetAndHead(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	Handler(NewChecker(time.Second)).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/readyz", nil))

	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("got status %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

// fakeClock is a settable time source for the cache.
type fakeClock struct{ now atomic.Int64 }

func (c *fakeClock) Now() time.Time          { return time.Unix(0, c.now.Load()) }
func (c *fakeClock) advance(d time.Duration) { c.now.Add(int64(d)) }

// countingCheck counts its runs and returns err.
func countingCheck(runs *atomic.Int32, err error) CheckFunc {
	return func(context.Context) error {
		runs.Add(1)
		return err
	}
}

func TestCached_ShouldReuseAResultWithinTheTTL(t *testing.T) {
	t.Parallel()

	var runs atomic.Int32
	clock := &fakeClock{}
	check := newCached(time.Minute, countingCheck(&runs, nil), clock.Now)

	for range 3 {
		if err := check(context.Background()); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	if got := runs.Load(); got != 1 {
		t.Errorf("got %d runs, want 1", got)
	}
}

func TestCached_ShouldRunAgainOnceTheTTLHasPassed(t *testing.T) {
	t.Parallel()

	var runs atomic.Int32
	clock := &fakeClock{}
	check := newCached(time.Minute, countingCheck(&runs, nil), clock.Now)

	_ = check(context.Background())
	clock.advance(time.Minute + time.Second)
	_ = check(context.Background())

	if got := runs.Load(); got != 2 {
		t.Errorf("got %d runs, want 2", got)
	}
}

func TestCached_ShouldReturnTheCachedError(t *testing.T) {
	t.Parallel()

	var runs atomic.Int32
	want := errors.New("agent has no key")
	check := newCached(time.Minute, countingCheck(&runs, want), (&fakeClock{}).Now)

	_ = check(context.Background())
	if err := check(context.Background()); !errors.Is(err, want) {
		t.Errorf("got %v, want %v", err, want)
	}
}

func TestCached_ShouldStartOneRunWhileAnotherIsStillInFlight(t *testing.T) {
	t.Parallel()

	var runs atomic.Int32
	release := make(chan struct{})
	defer close(release)
	check := newCached(time.Minute, func(ctx context.Context) error {
		runs.Add(1)
		return blocking(release)(ctx)
	}, (&fakeClock{}).Now)

	for range 3 {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		if err := check(ctx); err == nil {
			t.Error("got nil from a check still in flight, want the caller's timeout")
		}
		cancel()
	}

	if got := runs.Load(); got != 1 {
		t.Errorf("got %d runs, want 1: a hung check must not pile up goroutines", got)
	}
}
