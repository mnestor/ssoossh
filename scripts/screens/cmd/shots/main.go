//go:build screens

// Command shots captures the user-docs screenshots from the screenshot
// stack with headless Chrome: 1372 px wide, light theme, device pixel ratio
// 1, PNG. Every page is redacted before capture, and a page that still shows
// a local value is not written; any failed shot makes the run exit non-zero.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/mnestor/ssoossh/scripts/screens/internal/local"
)

//go:embed redact.js
var redactJS string

const (
	width         = 1372
	defaultHeight = 823
	shotTimeout   = 25 * time.Second
)

// idFiles collects repeated -ids flags.
type idFiles []string

func (f *idFiles) String() string     { return strings.Join(*f, ",") }
func (f *idFiles) Set(v string) error { *f = append(*f, v); return nil }

func main() {
	var ids idFiles
	list := flag.String("shots", "shots.json", "shot list")
	flag.Var(&ids, "ids", "KEY=VALUE file filling @KEY@ placeholders (repeatable)")
	docs := flag.String("docs", "user-docs", "the user-docs directory to write into")
	root := flag.String("root", "", "the stack's work directory, for redaction")
	base := flag.String("base", "http://localhost:8090", "where ssoosshd is reached")
	only := flag.String("only", "", "comma-separated shot names to take")
	flag.Parse()

	if err := run(*list, ids, *docs, *root, *base, *only); err != nil {
		log.Fatal(err)
	}
}

func run(list string, idPaths []string, docs, root, base, only string) error {
	ids := map[string]string{}
	for _, p := range idPaths {
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		m, err := readIDs(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		for k, v := range m {
			ids[k] = v
		}
	}
	raw, err := os.ReadFile(list)
	if err != nil {
		return err
	}
	shots, err := loadShots(raw, ids)
	if err != nil {
		return err
	}
	if only != "" {
		want := map[string]bool{}
		for _, n := range strings.Split(only, ",") {
			want[n] = true
		}
		var kept []shot
		for _, s := range shots {
			if want[s.Name] {
				kept = append(kept, s)
			}
		}
		shots = kept
	}

	c := capturer{base: base, docs: docs, values: local.Collect(root)}
	var failed []string
	for _, g := range byUser(shots) {
		failed = append(failed, c.session(g)...)
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d shot(s) failed: %s", len(failed), strings.Join(failed, ", "))
	}
	return nil
}

type capturer struct {
	base   string
	docs   string
	values local.Values
}

// session signs in as one user in a fresh browser profile and takes that
// user's shots, returning the names of those that failed.
func (c capturer) session(g userShots) []string {
	prof, err := os.MkdirTemp("", "screens-chrome")
	if err != nil {
		log.Printf("%s: %v", g.user, err)
		return names(g.shots)
	}
	defer os.RemoveAll(prof)
	opts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	opts = append(opts, chromedp.UserDataDir(prof), chromedp.WindowSize(width, defaultHeight), chromedp.Flag("hide-scrollbars", true))
	actx, cancel := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancel()
	ctx, cancel2 := chromedp.NewContext(actx)
	defer cancel2()

	if err := c.login(ctx, g.user); err != nil {
		log.Printf("sign in as %s: %v", g.user, err)
		return names(g.shots)
	}
	var failed []string
	for _, s := range g.shots {
		if err := c.take(ctx, s); err != nil {
			log.Printf("%s: %v", s.Name, err)
			failed = append(failed, s.Name)
			continue
		}
		fmt.Println("wrote", s.Name)
	}
	return failed
}

// login presses the user's button on the stack IdP and waits for the
// dashboard, which is where ssoosshd lands a fresh session.
func (c capturer) login(ctx context.Context, user string) error {
	media := chromedp.Func(func(ctx context.Context, _ *chromedp.Target) error {
		_, err := chromedp.Call(ctx, emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{
			{Name: "prefers-color-scheme", Value: "light"}, {Name: "prefers-reduced-motion", Value: "reduce"}}})
		return err
	})
	button := chromedp.CSS(`button[value="` + user + `"]`)
	if err := chromedp.Do(ctx, media, chromedp.EmulateViewport(width, defaultHeight),
		chromedp.Navigate(c.base+"/auth/login?return_to=/dashboard"),
		chromedp.WaitVisible(button), chromedp.Click(button)); err != nil {
		return err
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		// Errors here are a page mid-navigation; the deadline bounds them.
		path, err := chromedp.Run(ctx, chromedp.Evaluate[string](`location.pathname`))
		if err == nil && path == "/dashboard" {
			// The rail and its counts load after the route does.
			time.Sleep(time.Second)
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("did not reach /dashboard, stuck at %q", path)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// take loads, prepares, redacts, checks and writes one shot.
func (c capturer) take(ctx context.Context, s shot) error {
	h := int64(defaultHeight)
	if s.Height > 0 {
		h = int64(s.Height)
	}
	pairs, err := json.Marshal(c.values.PageMap())
	if err != nil {
		return err
	}
	steps := []chromedp.Action[chromedp.Void]{chromedp.EmulateViewport(width, h)}
	if s.URL != "" {
		steps = append(steps, chromedp.Navigate(c.base+s.URL))
	}
	if s.Wait != "" {
		steps = append(steps, chromedp.WaitVisible(chromedp.CSS(s.Wait)))
	}
	steps = append(steps, chromedp.Sleep(800*time.Millisecond))
	if s.JS != "" {
		steps = append(steps, chromedp.Evaluate[chromedp.Void](`(async () => { `+s.JS+` })()`, chromedp.EvalAwaitPromise))
	}
	steps = append(steps,
		chromedp.Sleep(time.Duration(s.Settle)*time.Millisecond),
		chromedp.Evaluate[chromedp.Void](`(`+redactJS+`)(`+string(pairs)+`)`))
	if s.Full {
		steps = append(steps, chromedp.Func(func(ctx context.Context, _ *chromedp.Target) error {
			ph, err := chromedp.Run(ctx, chromedp.Evaluate[float64](`Math.max(document.documentElement.scrollHeight, document.body.scrollHeight)`))
			if err != nil {
				return err
			}
			return chromedp.Do(ctx, chromedp.EmulateViewport(width, int64(math.Max(float64(h), ph))))
		}), chromedp.Sleep(600*time.Millisecond))
	}
	sctx, cancel := context.WithTimeout(ctx, shotTimeout)
	defer cancel()
	if err := chromedp.Do(sctx, steps...); err != nil {
		return err
	}

	// Everything a reader could see, form values and tooltips included.
	text, err := chromedp.Run(sctx, chromedp.Evaluate[string](`[document.body.innerText,
		...[...document.querySelectorAll('input, textarea')].map(e => e.value + ' ' + e.placeholder),
		...[...document.querySelectorAll('[title]')].map(e => e.title)].join('\n')`))
	if err != nil {
		return err
	}
	if leaks := c.values.Found(text); len(leaks) > 0 {
		return errors.New("page still shows " + strings.Join(leaks, ", ") + "; add a rule to local.PageMap")
	}

	p := page.CaptureScreenshotParams{Format: page.CaptureScreenshotFormatPng}
	if len(s.Clip) == 4 {
		p.Clip = &page.Viewport{X: s.Clip[0], Y: s.Clip[1], Width: s.Clip[2], Height: s.Clip[3], Scale: 1}
	}
	r, err := chromedp.Call(sctx, page.CaptureScreenshot, p)
	if err != nil {
		return err
	}
	out := s.outPath(c.docs)
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	return os.WriteFile(out, r.Data, 0o600)
}

func names(shots []shot) []string {
	n := make([]string, len(shots))
	for i, s := range shots {
		n[i] = s.Name
	}
	return n
}
