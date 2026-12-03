//go:build screens

package local

import (
	"slices"
	"strings"
	"testing"
)

var machine = Values{
	Root:      "/tmp/screens-123",
	Hostname:  "kestrel.local",
	MachineID: "0D9A3B1C-7E21-4C55-9F08-2B6A1D4E7C90",
	Username:  "alice",
}

func TestApplyPathsShouldMapStackPathsToSystemPaths(t *testing.T) {
	process := "ssoossh -c /tmp/screens-123/cli/ssoossh.yaml service enroll --key /tmp/screens-123/cli/svc/id_backup"
	got := Apply(machine.Paths(), process)
	want := "ssoossh service enroll --key /var/lib/svc/.ssh/id_backup"
	if got != want {
		t.Fatalf("Apply(Paths) = %q, want %q", got, want)
	}
}

// The CA key path is the one a reader sees on the Config page, so it must
// read as a server path rather than a generic state directory.
func TestApplyPathsShouldPreferTheMostSpecificPath(t *testing.T) {
	got := Apply(machine.Paths(), "/tmp/screens-123/srv/ca and /tmp/screens-123/srv/ssoossh.db")
	want := "/etc/ssoossh/ca_key and /var/lib/ssoossh/ssoossh.db"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestApplyPageMapShouldHideHostMachineAndLocalURLs(t *testing.T) {
	page := "kestrel.local kestrel 0D9A3B1C-7E21-4C55-9F08-2B6A1D4E7C90 http://localhost:8090/x ldap://127.0.0.1:3389"
	got := Apply(machine.PageMap(), page)
	for _, leak := range machine.Leaks() {
		if strings.Contains(got, leak) {
			t.Errorf("page still contains %q after Apply: %q", leak, got)
		}
	}
	if !strings.Contains(got, "https://ssh.example.com/x") {
		t.Errorf("public URL not substituted: %q", got)
	}
}

func TestLeaksShouldNameEveryLocalValue(t *testing.T) {
	leaks := machine.Leaks()
	for _, want := range []string{"/tmp/screens-123", "kestrel", "0D9A3B1C", "localhost", "127.0.0.1"} {
		if !slices.Contains(leaks, want) {
			t.Errorf("Leaks() = %v, missing %q", leaks, want)
		}
	}
}

// A username is a common word ("admin", "ops") that pages show legitimately,
// so it is rewritten in the fields that carry it, never searched for.
func TestLeaksShouldNotIncludeTheUsername(t *testing.T) {
	if slices.Contains(machine.Leaks(), machine.Username) {
		t.Fatalf("Leaks() includes the username %q", machine.Username)
	}
}

func TestFoundShouldReportWhatAPageStillShows(t *testing.T) {
	got := machine.Found("Host kestrel · machine 0D9A3B1C-5812 · served from /tmp/screens-123/srv")
	for _, want := range []string{"kestrel", "0D9A3B1C", "/tmp/screens-123"} {
		if !slices.Contains(got, want) {
			t.Errorf("Found = %v, missing %q", got, want)
		}
	}
}

// A short hostname is often a prefix of an ordinary word.
func TestFoundShouldNotFlagAHostnameInsideALongerWord(t *testing.T) {
	mac := Values{Hostname: "mac"}
	if got := mac.Found("Platform macOS 27.2.1"); len(got) != 0 {
		t.Fatalf("Found = %v on a page that only says macOS", got)
	}
	if got := Apply(mac.PageMap(), "Platform macOS 27.2.1"); got != "Platform macOS 27.2.1" {
		t.Fatalf("PageMap rewrote macOS: %q", got)
	}
}
