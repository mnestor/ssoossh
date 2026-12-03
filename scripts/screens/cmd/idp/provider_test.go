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

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

var testPeople = map[string]person{
	"jdoe": {Name: "Jane Doe", Email: "jane@example.com", Groups: []string{"soc"}, ServiceAccounts: []string{"svc-monitor"}},
}

func startProvider(t *testing.T) (*provider, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(nil)
	t.Cleanup(srv.Close)
	p, err := newProvider(srv.URL, testPeople)
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = p.routes()
	return p, srv
}

// signIn presses jdoe's button on the login page and returns the code the
// provider redirected back with.
func signIn(t *testing.T, srv *httptest.Server, user string) *http.Response {
	t.Helper()
	q := url.Values{"redirect_uri": {"http://localhost:8090/auth/callback"}, "state": {"st"}, "nonce": {"n-1"}}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.PostForm(srv.URL+"/authorize?"+q.Encode(), url.Values{"username": {user}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestDiscoveryShouldNameTheBaseAsIssuer(t *testing.T) {
	_, srv := startProvider(t)
	resp, err := http.Get(srv.URL + "/.well-known/openid-configuration")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var doc map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		t.Fatal(err)
	}
	if doc["issuer"] != srv.URL || doc["userinfo_endpoint"] != srv.URL+"/userinfo" {
		t.Fatalf("discovery = %v", doc)
	}
}

func TestSignInShouldIssueATokenWithThePersonsClaims(t *testing.T) {
	p, srv := startProvider(t)
	resp := signIn(t, srv, "jdoe")
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || loc.Query().Get("state") != "st" || loc.Query().Get("code") == "" {
		t.Fatalf("redirect = %q (%v)", resp.Header.Get("Location"), err)
	}

	tr, err := http.PostForm(srv.URL+"/token", url.Values{"code": {loc.Query().Get("code")}, "client_id": {"ssoossh"}})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Body.Close()
	var tok struct {
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
	}
	if err := json.NewDecoder(tr.Body).Decode(&tok); err != nil {
		t.Fatal(err)
	}
	parsed, err := jwt.ParseSigned(tok.IDToken, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		t.Fatal(err)
	}
	var std jwt.Claims
	var extra struct {
		Nonce           string   `json:"nonce"`
		Username        string   `json:"preferred_username"`
		Groups          []string `json:"groups"`
		ServiceAccounts []string `json:"service_accounts"`
	}
	if err := parsed.Claims(&p.key.PublicKey, &std, &extra); err != nil {
		t.Fatalf("token does not verify: %v", err)
	}
	if std.Issuer != srv.URL || std.Subject != "jdoe" || !slices.Contains(std.Audience, "ssoossh") {
		t.Errorf("standard claims = %+v", std)
	}
	if extra.Nonce != "n-1" || extra.Username != "jdoe" || !slices.Equal(extra.Groups, []string{"soc"}) ||
		!slices.Equal(extra.ServiceAccounts, []string{"svc-monitor"}) {
		t.Errorf("claims = %+v", extra)
	}

	// The same code must not work twice.
	again, err := http.PostForm(srv.URL+"/token", url.Values{"code": {loc.Query().Get("code")}})
	if err != nil {
		t.Fatal(err)
	}
	again.Body.Close()
	if again.StatusCode == http.StatusOK {
		t.Errorf("a code was redeemed twice")
	}
}

func TestUserinfoShouldAnswerForTheAccessToken(t *testing.T) {
	_, srv := startProvider(t)
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/userinfo", nil)
	req.Header.Set("Authorization", "Bearer at-jdoe")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got["sub"] != "jdoe" || got["email"] != "jane@example.com" {
		t.Fatalf("userinfo = %v", got)
	}
}

func TestSignInShouldRefuseAnUnknownPersonOrARemoteRedirect(t *testing.T) {
	_, srv := startProvider(t)
	if resp := signIn(t, srv, "mallory"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown person: status %d", resp.StatusCode)
	}
	q := url.Values{"redirect_uri": {"https://evil.example/cb"}}
	resp, err := http.PostForm(srv.URL+"/authorize?"+q.Encode(), url.Values{"username": {"jdoe"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("remote redirect: status %d", resp.StatusCode)
	}
}

func TestLoginPageShouldOfferAButtonPerPerson(t *testing.T) {
	_, srv := startProvider(t)
	resp, err := http.Get(srv.URL + "/authorize")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(b), `value="jdoe"`) {
		t.Fatalf("login page has no button for jdoe:\n%s", b)
	}
}
