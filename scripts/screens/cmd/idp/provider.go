//go:build screens

package main

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// person is one entry of people.json: what the provider says about them.
type person struct {
	Name            string   `json:"name"`
	Email           string   `json:"email"`
	Groups          []string `json:"groups"`
	OtherAccounts   []string `json:"other_accounts"`
	ServiceAccounts []string `json:"service_accounts"`
}

// pending is an authorization code waiting for the token endpoint.
type pending struct {
	nonce, user string
}

const keyID = "screens"

// provider is a minimal OIDC provider that signs in anyone in its people
// list at the press of a button: discovery, authorize, token, userinfo and
// JWKS. ssoosshd verifies its tokens exactly as it would a real provider's.
type provider struct {
	base   string
	key    *rsa.PrivateKey
	people map[string]person

	mu    sync.Mutex
	codes map[string]pending
}

// newProvider signs as base, which must be the URL ssoosshd reaches it at.
// The stack serves it as localhost rather than 127.0.0.1: the two are
// different sites to the browser, which would then withhold ssoosshd's
// strict state cookie on the way back.
func newProvider(base string, people map[string]person) (*provider, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("signing key: %w", err)
	}
	return &provider{base: base, key: key, people: people, codes: map[string]pending{}}, nil
}

func (p *provider) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", p.discovery)
	mux.HandleFunc("/authorize", p.authorize)
	mux.HandleFunc("POST /token", p.token)
	mux.HandleFunc("GET /userinfo", p.userinfo)
	mux.HandleFunc("GET /jwks", p.jwks)
	return mux
}

func (p *provider) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"issuer":                                p.base,
		"authorization_endpoint":                p.base + "/authorize",
		"token_endpoint":                        p.base + "/token",
		"userinfo_endpoint":                     p.base + "/userinfo",
		"jwks_uri":                              p.base + "/jwks",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported":      []string{"S256"},
	})
}

func (p *provider) jwks(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
		{Key: &p.key.PublicKey, KeyID: keyID, Algorithm: string(jose.RS256), Use: "sig"},
	}})
}

// authorize shows a button per person on GET; the button's POST signs that
// person in and sends the browser back with a code.
func (p *provider) authorize(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		p.loginPage(w)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	user := r.PostFormValue("username")
	if _, ok := p.people[user]; !ok {
		http.Error(w, "unknown person", http.StatusBadRequest)
		return
	}
	q := r.URL.Query()
	dest, err := url.Parse(q.Get("redirect_uri"))
	// Loopback only: this provider signs anyone in, so it must never hand a
	// code to anything but the local stack.
	if err != nil || (dest.Hostname() != "localhost" && dest.Hostname() != "127.0.0.1") {
		http.Error(w, "redirect_uri must be loopback", http.StatusBadRequest)
		return
	}
	code := randomHex(16)
	p.mu.Lock()
	p.codes[code] = pending{nonce: q.Get("nonce"), user: user}
	p.mu.Unlock()
	v := dest.Query()
	v.Set("code", code)
	v.Set("state", q.Get("state"))
	dest.RawQuery = v.Encode()
	http.Redirect(w, r, dest.String(), http.StatusFound) //nolint:gosec // G710: dest was checked above to be loopback.
}

func (p *provider) loginPage(w http.ResponseWriter) {
	names := make([]string, 0, len(p.people))
	for n := range p.people {
		names = append(names, n)
	}
	slices.Sort(names)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><title>Example IdP</title><body style="font-family:sans-serif;margin:4rem"><h1>Example IdP</h1><form method="POST">`)
	for _, n := range names {
		fmt.Fprintf(&b, `<p><button name="username" value="%s">Sign in as %s (%s)</button></p>`,
			html.EscapeString(n), html.EscapeString(n), html.EscapeString(p.people[n].Name))
	}
	b.WriteString(`</form>`)
	if _, err := w.Write([]byte(b.String())); err != nil {
		log.Printf("idp: login page: %v", err)
	}
}

// token redeems a code, once, for an ID token and an access token that
// names the person, which is all userinfo needs.
func (p *provider) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	code := r.PostFormValue("code")
	p.mu.Lock()
	pd, ok := p.codes[code]
	delete(p.codes, code)
	p.mu.Unlock()
	if !ok {
		http.Error(w, "unknown code", http.StatusBadRequest)
		return
	}
	clientID, _, ok := r.BasicAuth()
	if !ok {
		clientID = r.PostFormValue("client_id")
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: p.key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", keyID))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	now := time.Now()
	claims := p.claimsFor(pd.user)
	if pd.nonce != "" {
		claims["nonce"] = pd.nonce
	}
	idt, err := jwt.Signed(signer).Claims(jwt.Claims{
		Issuer: p.base, Subject: pd.user, Audience: jwt.Audience{clientID},
		Expiry: jwt.NewNumericDate(now.Add(time.Hour)), IssuedAt: jwt.NewNumericDate(now),
	}).Claims(claims).Serialize()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"access_token": "at-" + pd.user, "token_type": "Bearer", "expires_in": 3600, "id_token": idt})
}

func (p *provider) userinfo(w http.ResponseWriter, r *http.Request) {
	user, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer at-")
	if _, known := p.people[user]; !ok || !known {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	c := p.claimsFor(user)
	c["sub"] = user
	writeJSON(w, c)
}

func (p *provider) claimsFor(user string) map[string]any {
	pp := p.people[user]
	c := map[string]any{"preferred_username": user, "name": pp.Name, "email": pp.Email, "email_verified": true, "groups": pp.Groups}
	if len(pp.OtherAccounts) > 0 {
		c["other_accounts"] = pp.OtherAccounts
	}
	if len(pp.ServiceAccounts) > 0 {
		c["service_accounts"] = pp.ServiceAccounts
	}
	return c
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("idp: write response: %v", err)
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
