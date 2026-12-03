//go:build screens

// Command idp is the screenshot stack's OIDC provider. See provider.go, and
// scripts/screens/README.md for how the stack fits together.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:9000", "address to listen on")
	file := flag.String("people", "people.json", "who can sign in, with their claims")
	flag.Parse()

	raw, err := os.ReadFile(*file)
	if err != nil {
		log.Fatalf("idp: %v", err)
	}
	var people map[string]person
	if err := json.Unmarshal(raw, &people); err != nil {
		log.Fatalf("idp: %s: %v", *file, err)
	}
	_, port, err := net.SplitHostPort(*listen)
	if err != nil {
		log.Fatalf("idp: -listen: %v", err)
	}
	p, err := newProvider("http://localhost:"+port, people)
	if err != nil {
		log.Fatalf("idp: %v", err)
	}
	srv := &http.Server{Addr: *listen, Handler: p.routes(), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
