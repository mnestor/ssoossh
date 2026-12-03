package cmd

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bep/simplecobra"
)

// probeTarget is a stand-in health listener: /healthz always answers 200,
// /readyz answers readyStatus with a report naming one check.
func probeTarget(t *testing.T, readyStatus int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.WriteHeader(http.StatusOK)
		case "/readyz":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(readyStatus)
			if readyStatus == http.StatusOK {
				fmt.Fprint(w, `{"ready":true,"checks":{"nats":"ok"}}`)
				return
			}
			fmt.Fprint(w, `{"ready":false,"checks":{"nats":"connection lost"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

// closedAddress is a loopback address nothing listens on.
func closedAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve a port: %v", err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

type healthcheckResult struct {
	stderr string
	err    error
}

// runHealthcheck writes a config whose health.listen is listen and runs
// `ssoosshd -c <file> healthcheck <args>`.
func runHealthcheck(t *testing.T, listen string, args ...string) healthcheckResult {
	t.Helper()
	return runHealthcheckWithConfig(t, fmt.Sprintf("health:\n  listen: %q\n", listen), args...)
}

// runHealthcheckWithConfig runs `healthcheck` against a config file holding
// content.
func runHealthcheckWithConfig(t *testing.T, content string, args ...string) healthcheckResult {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ssoosshd.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	root := &RootCommand{commands: []simplecobra.Commander{newHealthcheckCommand()}}
	exec, err := simplecobra.New(root)
	if err != nil {
		t.Fatalf("build the command tree: %v", err)
	}
	var stdout, stderr bytes.Buffer
	root.CobraCommand().SetOut(&stdout)
	root.CobraCommand().SetErr(&stderr)

	_, err = exec.Execute(context.Background(), append([]string{"-c", path, "healthcheck"}, args...))
	return healthcheckResult{stderr: stderr.String(), err: err}
}

func TestHealthcheck(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		listen  func(t *testing.T) string
		args    []string
		wantErr bool
	}{
		{name: "should succeed when the instance is ready", listen: func(t *testing.T) string { return probeTarget(t, http.StatusOK) }},
		{name: "should fail when the instance is not ready", listen: func(t *testing.T) string { return probeTarget(t, http.StatusServiceUnavailable) }, wantErr: true},
		{name: "should succeed with --live while the instance is not ready", listen: func(t *testing.T) string { return probeTarget(t, http.StatusServiceUnavailable) }, args: []string{"--live"}},
		{name: "should fail when nothing answers", listen: closedAddress, wantErr: true},
		{name: "should fail when the health listener is off", listen: func(*testing.T) string { return "" }, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := runHealthcheck(t, tt.listen(t), tt.args...)
			if (r.err != nil) != tt.wantErr {
				t.Errorf("got error %v, want error: %v", r.err, tt.wantErr)
			}
		})
	}
}

func TestHealthcheck_ShouldNameTheFailingCheck(t *testing.T) {
	t.Parallel()

	r := runHealthcheck(t, probeTarget(t, http.StatusServiceUnavailable))

	if r.err == nil || !strings.Contains(r.err.Error(), "nats: connection lost") {
		t.Errorf("got error %v, want it to name the failing check", r.err)
	}
}

func TestHealthcheck_ShouldProbeTheAddressFlagOverTheConfig(t *testing.T) {
	t.Parallel()

	r := runHealthcheck(t, closedAddress(t), "--address", probeTarget(t, http.StatusOK))

	if r.err != nil {
		t.Errorf("got %v, want the probe to reach --address", r.err)
	}
}

// The listener is off by default, so the first healthcheck most operators
// run fails; the error has to say what to set.
func TestHealthcheck_ShouldSayHowToTurnTheListenerOnWhenItIsOff(t *testing.T) {
	t.Parallel()

	r := runHealthcheckWithConfig(t, "{}\n")

	if r.err == nil || !strings.Contains(r.err.Error(), "set health.listen") {
		t.Errorf("got error %v, want it to say to set health.listen", r.err)
	}
}
