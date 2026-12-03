//go:build screens

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/mnestor/ssoossh/scripts/screens/internal/local"
)

// seen is what the upstream server received for one request.
type seen struct {
	forwardedFor string
	host         string
	body         map[string]any
	raw          string
}

func newTestProxy(t *testing.T) (*proxy, *seen) {
	t.Helper()
	got := &seen{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.forwardedFor = r.Header.Get("X-Forwarded-For")
		got.host = r.Host
		b, _ := io.ReadAll(r.Body)
		got.raw = string(b)
		got.body = nil
		_ = json.Unmarshal(b, &got.body)
	}))
	t.Cleanup(upstream.Close)
	u, _ := url.Parse(upstream.URL)
	v := local.Values{Root: "/tmp/w", Hostname: "kestrel", MachineID: "0D9A3B1C-7E21-4C55-9F08-2B6A1D4E7C90", Username: "alice"}
	p := newProxy(u, "localhost:8090", v)
	p.set("198.51.100.23", "203.0.113.25", []string{"203.0.113.25/24"})
	return p, got
}

func send(p *proxy, userAgent, body string) {
	r := httptest.NewRequest(http.MethodPost, "/api/certs/user", strings.NewReader(body))
	r.Header.Set("User-Agent", userAgent)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Forwarded-For", "192.168.1.20")
	p.ServeHTTP(httptest.NewRecorder(), r)
}

func TestProxyShouldStampTheBrowserAddressOnBrowserRequests(t *testing.T) {
	p, got := newTestProxy(t)
	send(p, "Mozilla/5.0 Chrome/158", `{}`)
	if got.forwardedFor != "198.51.100.23" {
		t.Fatalf("X-Forwarded-For = %q, want the browser address", got.forwardedFor)
	}
	if got.host != "localhost:8090" {
		t.Fatalf("Host = %q, want the public host", got.host)
	}
}

func TestProxyShouldStampTheClientAddressOnCLIRequests(t *testing.T) {
	p, got := newTestProxy(t)
	send(p, "ssoossh/1.8.0", `{}`)
	if got.forwardedFor != "203.0.113.25" {
		t.Fatalf("X-Forwarded-For = %q, want the client address", got.forwardedFor)
	}
}

func TestProxyShouldReplaceWhatTheCLIReportsAboutThisMachine(t *testing.T) {
	p, got := newTestProxy(t)
	send(p, "ssoossh/1.8.0", `{
		"public_key": "ssh-ed25519 AAAA",
		"local_username": "alice", "requesting_user": "alice",
		"local_hostname": "kestrel", "machine_id": "0D9A3B1C-7E21-4C55-9F08-2B6A1D4E7C90",
		"remote_host": "192.168.1.20",
		"process": "ssoossh -c /tmp/w/cli/ssoossh.yaml ssh login --force",
		"requested_options": {"source_addresses": ["192.168.1.20/24", "fd00::20/64"]}
	}`)
	want := map[string]any{
		"public_key":      "ssh-ed25519 AAAA",
		"local_username":  local.PublicUser,
		"requesting_user": local.PublicUser,
		"local_hostname":  local.PublicHost,
		"machine_id":      local.PublicMachineID,
		"process":         "ssoossh ssh login --force",
	}
	for k, v := range want {
		if got.body[k] != v {
			t.Errorf("%s = %v, want %v", k, got.body[k], v)
		}
	}
	if _, ok := got.body["remote_host"]; ok {
		t.Errorf("remote_host was passed through: %v", got.body["remote_host"])
	}
	opts, _ := got.body["requested_options"].(map[string]any)
	addrs, _ := opts["source_addresses"].([]any)
	if len(addrs) != 1 || addrs[0] != "203.0.113.25/24" {
		t.Errorf("source_addresses = %v, want the set addresses", addrs)
	}
}

// The web UI's own posts carry what a person typed; rewriting them would
// change what the pictures claim the UI did.
func TestProxyShouldNotRewriteBrowserBodies(t *testing.T) {
	p, got := newTestProxy(t)
	body := `{"local_hostname":"kestrel","notification_email":"alice@example.com"}`
	send(p, "Mozilla/5.0 Chrome/158", body)
	if got.raw != body {
		t.Fatalf("browser body changed: %s", got.raw)
	}
}

func TestControlEndpointShouldSetTheAddresses(t *testing.T) {
	p, got := newTestProxy(t)
	w := httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/__screens?browser=198.51.100.61&client=203.0.113.40&addrs=203.0.113.40/24,2001:db8::40/64", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("control status %d", w.Code)
	}
	send(p, "ssoossh/1.8.0", `{"requested_options":{"source_addresses":[]}}`)
	if got.forwardedFor != "203.0.113.40" {
		t.Fatalf("X-Forwarded-For = %q after control", got.forwardedFor)
	}
	opts, _ := got.body["requested_options"].(map[string]any)
	var addrs []string
	for _, a := range opts["source_addresses"].([]any) {
		addrs = append(addrs, a.(string))
	}
	if !slices.Equal(addrs, []string{"203.0.113.40/24", "2001:db8::40/64"}) {
		t.Fatalf("source_addresses = %v", addrs)
	}
}
