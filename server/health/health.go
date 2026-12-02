// Package health answers liveness and readiness probes for ssoosshd: a
// set of named dependency checks, the HTTP handler that reports them, and
// the local listener that serves it in every run mode.
package health

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// CheckFunc reports whether one dependency is usable; nil means it is.
type CheckFunc func(ctx context.Context) error

// Check is one named dependency check. The name is what a report and the
// healthcheck command show.
type Check struct {
	Name string
	Run  CheckFunc
}

// Report is the outcome of one readiness pass: ready only when every
// check passed, and each check's result, "ok" or its error.
type Report struct {
	Ready  bool              `json:"ready"`
	Checks map[string]string `json:"checks"`
}

// statusOK is a passing check's entry in Report.Checks.
const statusOK = "ok"

// Checker runs a fixed set of checks, each bounded by the same timeout.
type Checker struct {
	checks  []Check
	timeout time.Duration
}

// NewChecker builds a Checker. timeout bounds each check separately.
func NewChecker(timeout time.Duration, checks ...Check) *Checker {
	return &Checker{checks: checks, timeout: timeout}
}

// Ready runs every check concurrently and reports them. A nil Checker has
// no checks and is ready.
//
// Each check runs in its own goroutine and is abandoned at the timeout,
// not only told to stop: a PKCS#11 call ignores its context, and a probe
// that waited on a hung HSM would hang the prober with it.
func (c *Checker) Ready(ctx context.Context) Report {
	report := Report{Ready: true, Checks: map[string]string{}}
	if c == nil {
		return report
	}

	results := make([]error, len(c.checks))
	var wg sync.WaitGroup
	for i, check := range c.checks {
		wg.Go(func() { results[i] = c.run(ctx, check.Run) })
	}
	wg.Wait()

	for i, check := range c.checks {
		if results[i] != nil {
			report.Ready = false
			report.Checks[check.Name] = results[i].Error()
			continue
		}
		report.Checks[check.Name] = statusOK
	}
	return report
}

// run runs one check and returns its error, or a timeout error once
// c.timeout has passed, whether or not the check has returned.
func (c *Checker) run(ctx context.Context, check CheckFunc) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- check(ctx) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return fmt.Errorf("no answer within %s", c.timeout)
	}
}

// Handler serves GET /healthz (liveness: 200 while the process can answer
// at all) and GET /readyz (200 when every check passes, else 503, with the
// report as JSON). It is for the local health listener: the report names
// each failing dependency and its error.
func Handler(c *Checker) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": statusOK})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		report := c.Ready(r.Context())
		writeJSON(w, StatusCode(report), report)
	})
	return mux
}

// StatusCode is the HTTP status a report is answered with.
func StatusCode(r Report) int {
	if r.Ready {
		return http.StatusOK
	}
	return http.StatusServiceUnavailable
}

// writeJSON writes v as the response body. A write error means the prober
// went away; the status line has already gone, so it is only logged.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("health listener: response not written", "error", err)
	}
}
