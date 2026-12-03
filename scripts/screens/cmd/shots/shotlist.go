//go:build screens

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// defaultUser is who a shot is taken as when it names nobody.
const defaultUser = "mnestor"

// shot is one entry of shots.json: one docs image.
type shot struct {
	Name   string    `json:"name"`   // the image's file name, without .png
	User   string    `json:"user"`   // who is signed in
	URL    string    `json:"url"`    // path on ssoosshd; @ID@ placeholders filled from the seed
	Wait   string    `json:"wait"`   // CSS selector that must be visible first
	JS     string    `json:"js"`     // run before capture, as the body of an async function
	Settle int       `json:"settle"` // extra milliseconds after JS
	Full   bool      `json:"full"`   // grow the viewport to the page's height
	Height int       `json:"height"` // viewport height; default 823
	Clip   []float64 `json:"clip"`   // x, y, width, height
	Public bool      `json:"public"` // served as-is from public/, outside Astro's image pipeline
}

// outPath is where the image goes under the user-docs directory.
func (s shot) outPath(docs string) string {
	if s.Public {
		return filepath.Join(docs, "public", "screens", s.Name+".png")
	}
	return filepath.Join(docs, "src", "assets", "screens", s.Name+".png")
}

// readIDs parses KEY=VALUE lines, as seed-data.sh writes them. An empty
// value means the seed did not create something a shot needs.
func readIDs(raw []byte) (map[string]string, error) {
	ids := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("ids: not KEY=VALUE: %q", line)
		}
		if v == "" {
			return nil, fmt.Errorf("ids: %s is empty; the seed did not record it", k)
		}
		ids[k] = v
	}
	return ids, sc.Err()
}

var placeholder = regexp.MustCompile(`@([A-Z0-9_]+)@`)

// loadShots parses the shot list and fills its placeholders. A placeholder
// with no value is an error rather than a page that turns out not found.
func loadShots(raw []byte, ids map[string]string) ([]shot, error) {
	var shots []shot
	if err := json.Unmarshal(raw, &shots); err != nil {
		return nil, fmt.Errorf("shot list: %w", err)
	}
	seen := map[string]bool{}
	for i := range shots {
		s := &shots[i]
		if s.Name == "" {
			return nil, fmt.Errorf("shot %d has no name", i)
		}
		if seen[s.Name] {
			return nil, fmt.Errorf("two shots are named %q", s.Name)
		}
		seen[s.Name] = true
		if s.User == "" {
			s.User = defaultUser
		}
		var missing []string
		s.URL = placeholder.ReplaceAllStringFunc(s.URL, func(m string) string {
			k := m[1 : len(m)-1]
			v, ok := ids[k]
			if !ok {
				missing = append(missing, k)
			}
			return v
		})
		if len(missing) > 0 {
			return nil, fmt.Errorf("shot %q: no value for %s", s.Name, strings.Join(missing, ", "))
		}
	}
	return shots, nil
}

// userShots are the shots taken in one signed-in session.
type userShots struct {
	user  string
	shots []shot
}

// byUser groups shots by user, users in order of first appearance, so one
// sign-in serves all of a user's shots.
func byUser(shots []shot) []userShots {
	var groups []userShots
	idx := map[string]int{}
	for _, s := range shots {
		i, ok := idx[s.User]
		if !ok {
			i = len(groups)
			idx[s.User] = i
			groups = append(groups, userShots{user: s.User})
		}
		groups[i].shots = append(groups[i].shots, s)
	}
	return groups
}
