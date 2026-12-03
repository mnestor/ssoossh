//go:build screens

// Package local names the values that identify the machine running the
// screenshot stack, and the public stand-ins the docs show instead. The
// proxy uses them to rewrite what the client reports before ssoosshd stores
// it; the capture tool uses them to redact pages and to refuse a capture
// that still shows one.
package local

import (
	"regexp"
	"strings"

	"github.com/mnestor/ssoossh/internal/hostinfo"
)

// Public stand-ins. The client's own report reads as a laptop; the server's
// instance name reads as the first of a fleet.
const (
	PublicUser      = "mnestor"
	PublicHost      = "laptop-07"
	PublicMachineID = "8F14E45F-CEEA-467A-9575-0D4E2A1C3B21"
	ServerInstance  = "ssoossh-a"
)

// Values are this machine's identifying values.
type Values struct {
	Root      string // the stack's work directory
	Hostname  string
	MachineID string
	Username  string
}

// Collect reads the values from the same code the client reports them with,
// so the two can never disagree about what has to be hidden.
func Collect(root string) Values {
	hc := hostinfo.Collect()
	return Values{Root: root, Hostname: hc.Hostname, MachineID: hc.MachineID, Username: hc.Username}
}

// Pair replaces From with To. Word pairs match only where no letter or digit
// touches From, so a host called "mac" leaves "macOS" alone.
type Pair struct {
	From string `json:"from"`
	To   string `json:"to"`
	Word bool   `json:"word"`
}

// Paths maps the stack's paths to ones a real install would have, most
// specific first. The client's config flag is dropped from command lines
// because a real user would not be passing one.
func (v Values) Paths() []Pair {
	if v.Root == "" {
		return nil
	}
	r := v.Root
	return []Pair{
		{From: "-c " + r + "/cli/ssoossh.yaml ", To: ""},
		{From: r + "/srv/ca", To: "/etc/ssoossh/ca_key"},
		{From: r + "/srv/", To: "/var/lib/ssoossh/"},
		{From: r + "/cli/svc/", To: "/var/lib/svc/.ssh/"},
		{From: r + "/cli/", To: "/home/" + PublicUser + "/"},
		{From: r, To: "/var/lib/ssoossh"},
	}
}

// Ports the stack listens on; run.sh starts everything on these.
var urls = []Pair{
	{From: "http://localhost:8090", To: "https://ssh.example.com"},
	{From: "localhost:8090", To: "ssh.example.com"},
	{From: "http://localhost:9000", To: "https://id.example.com"},
	{From: "localhost:9000", To: "id.example.com"},
	{From: "ldap://127.0.0.1:3389", To: "ldaps://ldap.example.com"},
	{From: "127.0.0.1/32", To: "10.0.0.5/32"},
	{From: "127.0.0.1", To: "10.0.0.5"},
}

// PageMap is everything a captured page is rewritten with.
func (v Values) PageMap() []Pair {
	m := []Pair{{From: "HeadlessChrome/", To: "Chrome/"}}
	m = append(m, v.Paths()...)
	m = append(m, urls...)
	if v.MachineID != "" {
		m = append(m,
			Pair{From: v.MachineID, To: PublicMachineID},
			Pair{From: strings.ToLower(v.MachineID), To: strings.ToLower(PublicMachineID)})
	}
	// Anything that reaches a page unrewritten by the proxy is the server's
	// own name for itself, such as the instance an LDAP sync ran on.
	for _, h := range v.hostnames() {
		m = append(m, Pair{From: h, To: ServerInstance, Word: true})
	}
	return m
}

// Leaks are the strings a finished page must not contain. The username is
// not one: it is often a common word ("admin", "ops") that pages show
// legitimately, so the proxy rewrites the fields that carry it instead.
func (v Values) Leaks() []string {
	l := []string{"localhost", "127.0.0.1"}
	if v.Root != "" {
		l = append(l, v.Root)
	}
	if hs := v.hostnames(); len(hs) > 0 {
		l = append(l, hs[len(hs)-1])
	}
	if len(v.MachineID) >= 8 {
		l = append(l, v.MachineID[:8])
	}
	return l
}

// hostnames is the full name, then its first label when that differs, so
// the longer form is replaced before the shorter one can split it.
func (v Values) hostnames() []string {
	if v.Hostname == "" {
		return nil
	}
	short, _, _ := strings.Cut(v.Hostname, ".")
	if short == v.Hostname {
		return []string{v.Hostname}
	}
	return []string{v.Hostname, short}
}

// wordRE matches s with no letter or digit on either side. redact.js uses
// the same rule in the page; Found uses it to check the result.
func wordRE(s string) *regexp.Regexp {
	return regexp.MustCompile(`(^|[^A-Za-z0-9])` + regexp.QuoteMeta(s) + `($|[^A-Za-z0-9])`)
}

// Found reports which leaks text still contains.
func (v Values) Found(text string) []string {
	var found []string
	for _, l := range v.Leaks() {
		if wordRE(l).MatchString(text) {
			found = append(found, l)
		}
	}
	return found
}

// Apply runs the pairs over s in order, as redact.js does in the page.
func Apply(pairs []Pair, s string) string {
	for _, p := range pairs {
		if p.From == "" || p.From == p.To {
			continue
		}
		if !p.Word {
			s = strings.ReplaceAll(s, p.From, p.To)
			continue
		}
		re := wordRE(p.From)
		// Boundary characters are consumed by a match, so run until stable to
		// catch adjacent occurrences.
		for range 8 {
			next := re.ReplaceAllString(s, "${1}"+strings.ReplaceAll(p.To, "$", "$$")+"${2}")
			if next == s {
				break
			}
			s = next
		}
	}
	return s
}
