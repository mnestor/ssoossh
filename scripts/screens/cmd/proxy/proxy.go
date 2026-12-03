//go:build screens

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"

	"github.com/mnestor/ssoossh/scripts/screens/internal/local"
)

// proxy fronts ssoosshd. Every request gets a documentation-range
// X-Forwarded-For: the browser's address for the web UI, the client's for
// the CLI, so one machine can play both and still be told apart. CLI bodies
// lose what they say about this machine before ssoosshd stores them.
type proxy struct {
	rp    *httputil.ReverseProxy
	local local.Values
	paths []local.Pair

	mu      sync.Mutex
	browser string
	client  string
	addrs   []string
}

func newProxy(upstream *url.URL, publicHost string, v local.Values) *proxy {
	rp := &httputil.ReverseProxy{
		// Rewrite, not Director: Director would append this proxy's peer to
		// X-Forwarded-For, and the pictures should show one address.
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstream)
			// ssoosshd builds links from the Host it is asked for.
			pr.Out.Host = publicHost
			pr.Out.Header["X-Forwarded-For"] = pr.In.Header["X-Forwarded-For"]
		},
		// Approval outcomes stream over SSE; buffering would hold them back.
		FlushInterval: -1,
	}
	return &proxy{rp: rp, local: v, paths: v.Paths()}
}

func (p *proxy) set(browser, client string, addrs []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if browser != "" {
		p.browser = browser
	}
	if client != "" {
		p.client = client
	}
	if len(addrs) > 0 {
		p.addrs = addrs
	}
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/__screens" {
		p.control(w, r)
		return
	}
	p.mu.Lock()
	browser, client, addrs := p.browser, p.client, append([]string(nil), p.addrs...)
	p.mu.Unlock()

	// The client names itself in its User-Agent; everything else is the web UI.
	isCLI := strings.Contains(strings.ToLower(r.UserAgent()), "ssoossh")
	r.Header.Del("X-Forwarded-For")
	if isCLI {
		r.Header.Set("X-Forwarded-For", client)
	} else {
		r.Header.Set("X-Forwarded-For", browser)
	}
	if isCLI && r.Body != nil && strings.Contains(r.Header.Get("Content-Type"), "json") {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read body: "+err.Error(), http.StatusBadGateway)
			return
		}
		body = p.scrub(body, addrs)
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
	}
	p.rp.ServeHTTP(w, r)
}

// control sets the addresses for the requests that follow:
// /__screens?browser=..&client=..&addrs=a,b. Values left out are kept.
func (p *proxy) control(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var addrs []string
	if a := q.Get("addrs"); a != "" && a != "x" {
		addrs = strings.Split(a, ",")
	}
	// "x" keeps a value, so a caller can set one field positionally.
	keep := func(s string) string {
		if s == "x" {
			return ""
		}
		return s
	}
	p.set(keep(q.Get("browser")), keep(q.Get("client")), addrs)
	p.mu.Lock()
	defer p.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{"browser": p.browser, "client": p.client, "addrs": p.addrs}); err != nil {
		log.Printf("proxy: control response: %v", err)
	}
}

// scrub rewrites a CLI request body. A body that is not a JSON object is
// passed on unchanged: the server will refuse it on its own terms.
func (p *proxy) scrub(body []byte, addrs []string) []byte {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return body
	}
	p.rewrite(m, addrs)
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

// rewrite walks the body. The host fields are replaced by name rather than
// by searching for this machine's values, which a short hostname or a
// common username would match in unrelated text.
func (p *proxy) rewrite(v any, addrs []string) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			switch k {
			case "local_username", "requesting_user":
				t[k] = local.PublicUser
			case "local_hostname":
				t[k] = local.PublicHost
			case "machine_id":
				t[k] = local.PublicMachineID
			case "remote_host":
				delete(t, k)
			case "source_addresses":
				t[k] = addrs
			default:
				if s, ok := x.(string); ok {
					t[k] = local.Apply(p.paths, s)
				} else {
					p.rewrite(x, addrs)
				}
			}
		}
	case []any:
		for i, x := range t {
			if s, ok := x.(string); ok {
				t[i] = local.Apply(p.paths, s)
			} else {
				p.rewrite(x, addrs)
			}
		}
	}
}
