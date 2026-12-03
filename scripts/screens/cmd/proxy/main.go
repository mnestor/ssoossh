//go:build screens

// Command proxy fronts the screenshot stack's ssoosshd. See proxy.go, and
// scripts/screens/README.md for how the stack fits together.
package main

import (
	"flag"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/mnestor/ssoossh/scripts/screens/internal/local"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8090", "address to listen on")
	upstream := flag.String("upstream", "http://127.0.0.1:8081", "ssoosshd's own listener")
	public := flag.String("public-host", "localhost:8090", "Host header ssoosshd is asked for")
	root := flag.String("root", "", "the stack's work directory, whose paths are rewritten in CLI bodies")
	flag.Parse()

	u, err := url.Parse(*upstream)
	if err != nil {
		log.Fatalf("proxy: -upstream: %v", err)
	}
	p := newProxy(u, *public, local.Collect(*root))
	p.set("198.51.100.23", "203.0.113.25", []string{"203.0.113.25/24", "2001:db8:4f2a:10::25/64"})
	srv := &http.Server{Addr: *listen, Handler: p, ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
