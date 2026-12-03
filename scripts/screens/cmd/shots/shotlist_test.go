//go:build screens

package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestReadIDsShouldParseKeyValueLines(t *testing.T) {
	got, err := readIDs([]byte("# written by seed-data.sh\nPAMCERT=d9fd7599\n\nWEBKEY=nss_za2xdps9\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got["PAMCERT"] != "d9fd7599" || got["WEBKEY"] != "nss_za2xdps9" || len(got) != 2 {
		t.Fatalf("readIDs = %v", got)
	}
}

func TestReadIDsShouldRejectAnEmptyValue(t *testing.T) {
	if _, err := readIDs([]byte("PAMCERT=\n")); err == nil {
		t.Fatal("an empty id was accepted; the shot would open a not-found page")
	}
}

func TestLoadShotsShouldFillPlaceholdersAndDefaultTheUser(t *testing.T) {
	raw := `[{"name":"cert-detail","url":"/certs/@PAMCERT@"},{"name":"nss-key","user":"kchen","url":"/nss-keys/@WEBKEY@/rotation"}]`
	shots, err := loadShots([]byte(raw), map[string]string{"PAMCERT": "abc", "WEBKEY": "nss_1"})
	if err != nil {
		t.Fatal(err)
	}
	if shots[0].URL != "/certs/abc" || shots[0].User != defaultUser {
		t.Errorf("first shot = %+v", shots[0])
	}
	if shots[1].URL != "/nss-keys/nss_1/rotation" || shots[1].User != "kchen" {
		t.Errorf("second shot = %+v", shots[1])
	}
}

// A placeholder nobody filled would capture a not-found page and still
// "succeed", which is how stale ids went unnoticed before.
func TestLoadShotsShouldRejectAnUnfilledPlaceholder(t *testing.T) {
	_, err := loadShots([]byte(`[{"name":"x","url":"/certs/@PAMCERT@"}]`), map[string]string{})
	if err == nil || !strings.Contains(err.Error(), "PAMCERT") {
		t.Fatalf("err = %v, want one naming PAMCERT", err)
	}
}

func TestLoadShotsShouldRejectADuplicateName(t *testing.T) {
	_, err := loadShots([]byte(`[{"name":"x","url":"/a"},{"name":"x","url":"/b"}]`), nil)
	if err == nil {
		t.Fatal("two shots writing the same file were accepted")
	}
}

func TestOutPathShouldPlacePublicShotsUnderPublicScreens(t *testing.T) {
	docs := "/repo/user-docs"
	if got := (shot{Name: "dashboard"}).outPath(docs); got != filepath.Join(docs, "src/assets/screens/dashboard.png") {
		t.Errorf("asset path = %s", got)
	}
	if got := (shot{Name: "dashboard-hero", Public: true}).outPath(docs); got != filepath.Join(docs, "public/screens/dashboard-hero.png") {
		t.Errorf("public path = %s", got)
	}
}

func TestByUserShouldKeepListOrderWithinEachUser(t *testing.T) {
	groups := byUser([]shot{{Name: "a", User: "mnestor"}, {Name: "k", User: "kchen"}, {Name: "b", User: "mnestor"}})
	if len(groups) != 2 || groups[0].user != "mnestor" || groups[1].user != "kchen" {
		t.Fatalf("groups = %+v", groups)
	}
	if groups[0].shots[0].Name != "a" || groups[0].shots[1].Name != "b" {
		t.Fatalf("order within mnestor = %+v", groups[0].shots)
	}
}
