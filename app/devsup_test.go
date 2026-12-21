package app

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"openholm.com/core/module"
)

// fakeChild is an in-process HTTP server standing in for the child "openholm-dev serve".
type fakeChild struct {
	srv  *http.Server
	done chan struct{}
}

func (c *fakeChild) Done() <-chan struct{} { return c.done }
func (c *fakeChild) Stop(time.Duration)    { c.srv.Close(); <-c.done }
func (c *fakeChild) Output() string        { return "" }

// devRig runs a supervisor whose build and start are fakes: build n (1-based) returns build(n), start n serves
// "child n" on the child address.
type devRig struct {
	sup            *devSup
	front          *httptest.Server
	builds, starts atomic.Int32
}

func newDevRig(t *testing.T, roots []string, build func(n int) (string, error)) *devRig {
	t.Helper()
	quietLogs(t)
	rig := &devRig{}
	s := newDevSup(freeAddr(t), roots, nil)
	s.interval = 20 * time.Millisecond
	s.log = io.Discard
	s.build = func(context.Context) (string, error) { return build(int(rig.builds.Add(1))) }
	s.start = func(context.Context) (devChild, error) {
		n := rig.starts.Add(1)
		ln, err := net.Listen("tcp", s.childAddr)
		if err != nil {
			return nil, err
		}
		mux := http.NewServeMux()
		mux.HandleFunc("/_health", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "ok\n") })
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, "child %d host %s", n, r.Host)
		})
		c := &fakeChild{srv: &http.Server{Handler: mux}, done: make(chan struct{})}
		go func() { c.srv.Serve(ln); close(c.done) }()
		return c, nil
	}
	rig.sup = s
	rig.front = httptest.NewServer(s.Handler())
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { s.run(ctx); close(stopped) }()
	t.Cleanup(func() {
		cancel()
		<-stopped
		rig.front.Close()
	})
	return rig
}

// freeAddr is a loopback address nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// fetch sends a GET through the supervisor with the Accept header and the Host.
func (rig *devRig) fetch(t *testing.T, path, accept, host string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", rig.front.URL+path, nil)
	req.Header.Set("Accept", accept)
	if host != "" {
		req.Host = host
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// waitFor polls cond for up to 5 s.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (rig *devRig) waitBody(t *testing.T, want string) {
	t.Helper()
	waitFor(t, "a page with "+want, func() bool {
		_, body := rig.fetch(t, "/", "text/html", "")
		return strings.Contains(body, want)
	})
}

// sseEvents subscribes to /_dev/events and returns the events as they come, after the hello one.
func (rig *devRig) sseEvents(t *testing.T) <-chan devEvent {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", rig.front.URL+"/_dev/events", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("events Content-Type = %q", ct)
	}
	ch := make(chan devEvent, 16)
	hello := make(chan struct{})
	go func() {
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		var ev devEvent
		var data []string
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				ev.name = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = append(data, strings.TrimPrefix(line, "data: "))
			case line == "" && ev.name != "":
				ev.data = strings.Join(data, "\n")
				if ev.name == "hello" {
					close(hello)
				} else {
					ch <- ev
				}
				ev, data = devEvent{}, nil
			}
		}
	}()
	select {
	case <-hello:
	case <-time.After(5 * time.Second):
		t.Fatal("no hello event")
	}
	return ch
}

func nextEvent(t *testing.T, ch <-chan devEvent) devEvent {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return devEvent{}
	}
}

// touch changes a file's content and moves its mtime forward, so a coarse clock still sees the change. The new
// file is renamed into place: a poll never sees a half-done change (written, but the mtime not moved yet).
func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(t.TempDir(), "touch")
	if err := os.WriteFile(tmp, []byte("package x // "+time.Now().String()+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Duration(touches.Add(1)) * time.Second)
	if err := os.Chtimes(tmp, later, later); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

var touches atomic.Int64

func TestDevProxiesToChild(t *testing.T) {
	rig := newDevRig(t, nil, func(int) (string, error) { return "", nil })
	rig.waitBody(t, "child 1")
	code, body := rig.fetch(t, "/some/page", "text/html", "site.localhost")
	if code != 200 || body != "child 1 host site.localhost" {
		t.Errorf("got %d %q, want the child's page with the Host kept", code, body)
	}
	if code, _ := rig.fetch(t, "/api/x", "application/json", ""); code != 200 {
		t.Errorf("API through the proxy: %d", code)
	}
}

func TestDevBuildFailureOverlay(t *testing.T) {
	const msg = "./cmd/server/main.go:3:2: undefined: foo & <bar>"
	rig := newDevRig(t, nil, func(int) (string, error) { return msg + "\n", fmt.Errorf("exit status 1") })
	waitFor(t, "the failed build", func() bool { return rig.builds.Load() > 0 })
	waitFor(t, "the overlay", func() bool {
		_, body := rig.fetch(t, "/", "text/html,application/xhtml+xml", "")
		return strings.Contains(body, "undefined: foo")
	})
	code, body := rig.fetch(t, "/", "text/html,application/xhtml+xml", "")
	if code != http.StatusServiceUnavailable {
		t.Errorf("overlay status = %d, want 503", code)
	}
	for _, want := range []string{"Build failed", "undefined: foo &amp; &lt;bar&gt;", "<pre", `<script src="/_dev/live.js" defer></script>`} {
		if !strings.Contains(body, want) {
			t.Errorf("overlay %q does not contain %q", body, want)
		}
	}
	code, body = rig.fetch(t, "/api/sites", "application/json", "")
	if code != http.StatusServiceUnavailable || strings.Contains(body, "<pre") {
		t.Errorf("API request: %d %q, want a plain 503", code, body)
	}
	if n := rig.starts.Load(); n != 0 {
		t.Errorf("child started %d times after a failed build", n)
	}
}

func TestDevKeepsOldChildOnBadRebuild(t *testing.T) {
	root := t.TempDir()
	touch(t, filepath.Join(root, "a.go"))
	rig := newDevRig(t, []string{root}, func(n int) (string, error) {
		if n == 1 {
			return "", nil
		}
		return "a.go:1:1: expected 'package', found oops\n", fmt.Errorf("exit status 1")
	})
	rig.waitBody(t, "child 1")
	events := rig.sseEvents(t)
	touch(t, filepath.Join(root, "a.go"))
	ev := nextEvent(t, events)
	if ev.name != "error" || !strings.Contains(ev.data, "expected 'package', found oops") {
		t.Errorf("event %+v, want error with the compiler output", ev)
	}
	if code, body := rig.fetch(t, "/", "text/html", ""); code != 200 || !strings.HasPrefix(body, "child 1") {
		t.Errorf("after a bad rebuild: %d %q, want the old child", code, body)
	}
	if n := rig.starts.Load(); n != 1 {
		t.Errorf("starts = %d, want 1", n)
	}
}

func TestDevRestartOnGoChange(t *testing.T) {
	root := t.TempDir()
	touch(t, filepath.Join(root, "core", "a.go"))
	rig := newDevRig(t, []string{root}, func(int) (string, error) { return "", nil })
	rig.waitBody(t, "child 1")
	events := rig.sseEvents(t)

	touch(t, filepath.Join(root, "core", "a.go"))
	if ev := nextEvent(t, events); ev.name != "reload" {
		t.Errorf("event %+v, want reload", ev)
	}
	if b, s := rig.builds.Load(), rig.starts.Load(); b != 2 || s != 2 {
		t.Errorf("builds %d, starts %d; want 2 and 2", b, s)
	}
	if _, body := rig.fetch(t, "/", "text/html", ""); !strings.HasPrefix(body, "child 2") {
		t.Errorf("after the restart: %q, want child 2", body)
	}

	// Below a skipped dir: no rebuild.
	touch(t, filepath.Join(root, "admin", "node_modules", "x", "x.go"))
	touch(t, filepath.Join(root, "data", "x.go"))
	time.Sleep(10 * rig.sup.interval)
	if b := rig.builds.Load(); b != 2 {
		t.Errorf("builds = %d after non-watched changes, want 2", b)
	}
	touch(t, filepath.Join(root, "go.mod"))
	if ev := nextEvent(t, events); ev.name != "reload" {
		t.Errorf("go.mod change: event %+v, want reload", ev)
	}
}

// Every file under a use dir rebuilds (modules embed templates, strings, migrations, scripts), except the non-Go
// files of a theme (the dev theme reload reads them) or of a JS project (Vite owns the admin), tests, dot files and
// the skipped dirs.
func TestDevWatchRules(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"core/a.go", "mods/blocks/templates/x.html", "mods/blocks/migrations/sqlite/00001.sql",
		"themes/t/theme.json", "themes/t/templates/page.html", "themes/t/t.go",
		"admin/package.json", "admin/src/App.svelte", "admin/handler.go"} {
		touch(t, filepath.Join(root, f))
	}
	rig := newDevRig(t, []string{root}, func(int) (string, error) { return "", nil })
	rig.waitBody(t, "child 1")
	events := rig.sseEvents(t)

	for _, f := range []string{"themes/t/templates/page.html", "themes/t/theme.json", "themes/t/i18n/en.json",
		"admin/src/App.svelte", "core/a_test.go", "core/testdata/x.html", "core/.a.go.swp", "core/a.go~",
		".superpowers/report.md", "mods/.DS_Store"} {
		touch(t, filepath.Join(root, f))
	}
	time.Sleep(10 * rig.sup.interval)
	if b := rig.builds.Load(); b != 1 {
		t.Fatalf("builds = %d after theme, admin, test and dot file changes, want 1", b)
	}
	for i, f := range []string{"mods/blocks/templates/x.html", "mods/blocks/migrations/sqlite/00001.sql", "themes/t/t.go", "admin/handler.go"} {
		touch(t, filepath.Join(root, f))
		if ev := nextEvent(t, events); ev.name != "reload" {
			t.Fatalf("%s: event %+v, want reload", f, ev)
		}
		time.Sleep(5 * rig.sup.interval)
		if b, want := rig.builds.Load(), int32(i+2); b != want {
			t.Errorf("%s: builds = %d, want %d (exactly one per change)", f, b, want)
		}
	}
}

func TestDevNotifyLoopbackOnly(t *testing.T) {
	quietLogs(t)
	s := newDevSup(freeAddr(t), nil, nil)
	h := s.Handler()
	events, unsub := s.hub.sub()
	defer unsub()

	type req struct{ remote, token, ctype, origin, body string }
	good := req{"127.0.0.1:4000", s.token, "application/json", "", `{"event":"reload"}`}
	post := func(q req) int {
		r := httptest.NewRequest("POST", "/_dev/notify", strings.NewReader(q.body))
		r.RemoteAddr = q.remote
		if q.token != "" {
			r.Header.Set(devTokenHeader, q.token)
		}
		if q.ctype != "" {
			r.Header.Set("Content-Type", q.ctype)
		}
		if q.origin != "" {
			r.Header.Set("Origin", q.origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Code
	}
	if len(s.token) < 32 {
		t.Fatalf("token %q is too short", s.token)
	}
	refused := []struct {
		what string
		q    req
		want int
	}{
		{"from another host", req{"192.0.2.1:4000", good.token, good.ctype, "", good.body}, http.StatusForbidden},
		{"no token", req{good.remote, "", good.ctype, "", good.body}, http.StatusForbidden},
		{"wrong token", req{good.remote, strings.Repeat("0", len(s.token)), good.ctype, "", good.body}, http.StatusForbidden},
		{"with an Origin", req{good.remote, good.token, good.ctype, "http://127.0.0.1:8080", good.body}, http.StatusForbidden},
		{"form post", req{good.remote, good.token, "text/plain", "", good.body}, http.StatusUnsupportedMediaType},
		{"unknown event", req{good.remote, good.token, good.ctype, "", `{"event":"shutdown"}`}, http.StatusBadRequest},
		{"css elsewhere", req{good.remote, good.token, good.ctype, "", `{"event":"css","data":"https://evil.example/x.css"}`}, http.StatusBadRequest},
		{"css protocol-relative", req{good.remote, good.token, good.ctype, "", `{"event":"css","data":"//evil.example/x.css"}`}, http.StatusBadRequest},
		{"css backslash", req{good.remote, good.token, good.ctype, "", `{"event":"css","data":"/\\evil.example/x.css"}`}, http.StatusBadRequest},
	}
	for _, c := range refused {
		if code := post(c.q); code != c.want {
			t.Errorf("%s: %d, want %d", c.what, code, c.want)
		}
	}
	select {
	case ev := <-events:
		t.Fatalf("event %+v sent for a refused notify", ev)
	default:
	}
	if code := post(req{"[::1]:4000", s.token, "application/json; charset=utf-8", "", `{"event":"css","data":"/_assets/css/site.0123456789.css"}`}); code != http.StatusNoContent {
		t.Errorf("from loopback with the token: %d, want 204", code)
	}
	if ev := <-events; ev != (devEvent{"css", "/_assets/css/site.0123456789.css"}) {
		t.Errorf("event %+v", ev)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/_dev/notify", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET notify: %d, want 405", rec.Code)
	}

	// The child side: devNotify posts only inside an openholm dev child, with the token.
	front := httptest.NewServer(h)
	defer front.Close()
	t.Setenv("OPENHOLM_DEV_NOTIFY", front.URL+"/_dev/notify")
	t.Setenv("OPENHOLM_DEV_TOKEN", s.token)
	t.Setenv("OPENHOLM_DEV_CHILD", "")
	devNotify("reload", "")
	t.Setenv("OPENHOLM_DEV_CHILD", "1")
	devNotify("error", "page.html:3: boom")
	if ev := nextEvent(t, events); ev != (devEvent{"error", "page.html:3: boom"}) {
		t.Errorf("devNotify: event %+v, want only the one sent as a child", ev)
	}
}

// livePageMod renders the theme's "page" template at /page.
type livePageMod struct{}

func (livePageMod) Info() module.Info { return module.Info{Name: "pagemod", Version: "0.1.0"} }
func (livePageMod) Register(r module.Registrar) error {
	rd := r.Renderer()
	r.PublicRoute("GET", "/page", func(w http.ResponseWriter, req *http.Request) {
		rd.Render(w, req, http.StatusOK, "page", nil)
	})
	return nil
}

func TestNoDevRoutesInProduction(t *testing.T) {
	const tag = `<script src="/_dev/live.js" defer></script>`
	th := testTheme(t, "w", map[string]string{"templates/page.html": `{{define "page"}}<html><body><p>hi</p></body></html>{{end}}`})
	for _, dev := range []bool{false, true} {
		cfg := themeCfg(t)
		cfg.Dev = dev
		a, err := New(context.Background(), cfg, livePageMod{}, th)
		if err != nil {
			t.Fatal(err)
		}
		defer a.Close()
		if err := a.Migrate(context.Background()); err != nil {
			t.Fatal(err)
		}
		createSite(t, a, "w.localhost", "w")
		if rec := get(a, "w.localhost", "/_dev/live.js"); rec.Code != http.StatusNotFound {
			t.Errorf("dev %v: /_dev/live.js from the server: %d, want 404 (only the supervisor serves it)", dev, rec.Code)
		}
		body := get(a, "w.localhost", "/page").Body.String()
		if want := "<p>hi</p>" + tag + "</body>"; dev && !strings.Contains(body, want) {
			t.Errorf("dev page %q does not contain %q", body, want)
		}
		if !dev && strings.Contains(body, "/_dev/") {
			t.Errorf("production page %q has a dev script", body)
		}
	}
}

// A child asks for a restart without a rebuild (a theme's block schemas or settings changed): the supervisor starts
// it again and the browsers reload once it is up.
func TestDevRestartOnNotify(t *testing.T) {
	rig := newDevRig(t, nil, func(int) (string, error) { return "", nil })
	rig.waitBody(t, "child 1")
	events := rig.sseEvents(t)
	req := httptest.NewRequest("POST", "/_dev/notify", strings.NewReader(`{"event":"restart"}`))
	req.RemoteAddr = "127.0.0.1:4000"
	req.Header.Set(devTokenHeader, rig.sup.token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	rig.sup.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("restart notify: %d", rec.Code)
	}
	if ev := nextEvent(t, events); ev != (devEvent{"reload", ""}) {
		t.Fatalf("event %+v, want reload after the restart", ev)
	}
	if b, s := rig.builds.Load(), rig.starts.Load(); b != 1 || s != 2 {
		t.Errorf("builds %d, starts %d; want 1 and 2", b, s)
	}
}

// The data dir is skipped by its path, whatever its name, and so are the installation's backups/ and bin/.
func TestDevScanSkipsPaths(t *testing.T) {
	root := t.TempDir()
	touch(t, filepath.Join(root, "a.go"))
	skip := map[string]bool{filepath.Join(root, "store"): true, filepath.Join(root, "backups"): true, filepath.Join(root, "bin"): true}
	b0, all0 := devScan([]string{root}, nil, skip)
	for _, f := range []string{"store/dev/x.go", "backups/openholm.db", "bin/openholm"} {
		touch(t, filepath.Join(root, f))
	}
	if b, all := devScan([]string{root}, nil, skip); b != b0 || all != all0 {
		t.Fatal("a change in a skipped path changed the signature")
	}
	touch(t, filepath.Join(root, "mod", "bin", "x.go")) // only the given paths are skipped, not every bin/
	if b, _ := devScan([]string{root}, nil, skip); b == b0 {
		t.Fatal("mod/bin/x.go not watched")
	}
}
