package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"html"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/mod/modfile"

	"openholm.com/core/config"
)

// openholm dev: a supervisor that builds the installation, runs it as a child "serve" on an internal
// port and proxies the public port to it. It watches the files of the go.work modules (devScan), rebuilds and
// restarts the child on a change, and keeps the live-reload channel (/_dev/events, /_dev/live.js) across restarts.

const (
	devCommand    = "dev"
	devChildAddr  = "127.0.0.1:18081"
	devPoll       = time.Second
	devStopWait   = 5 * time.Second
	devHealthWait = 2 * time.Minute
	devTailBytes  = 8 << 10 // child output kept for the overlay
	devScriptTag  = `<script src="/_dev/live.js" defer></script>`
	// devTokenHeader carries the per-run token (OPENHOLM_DEV_TOKEN) the child proves itself with on /_dev/notify.
	devTokenHeader = "X-Openholm-Dev-Token"
)

// devSkipDirs are never walked for changes; nor are dot dirs (.git, .superpowers).
var devSkipDirs = map[string]bool{"node_modules": true, "dist": true, "data": true, ".git": true, "testdata": true}

// devEvents are the events a child may notify. "restart" goes to the supervisor, not the browsers: the child's
// theme changed what it registered at start, so it is started again, without a rebuild.
var devEvents = map[string]bool{"reload": true, "css": true, "error": true, "restart": true}

// devChild is a running child server.
type devChild interface {
	Done() <-chan struct{} // closed once the process exited
	Stop(wait time.Duration)
	Output() string // the tail of what it printed
}

type devSup struct {
	childAddr string
	roots     []string        // dirs walked for changes
	files     []string        // single files watched too (go.work)
	skip      map[string]bool // paths never walked (the data dir, the installation's backups/ and bin/)
	interval  time.Duration
	build     func(ctx context.Context) (string, error) // returns the compiler output
	start     func(ctx context.Context) (devChild, error)
	log       io.Writer

	hub        devHub
	proxy      *httputil.ReverseProxy
	token      string        // per run; only the child knows it
	restartReq chan struct{} // a child's restart request, for run

	mu       sync.Mutex
	child    devChild // nil while none runs
	up       bool     // the child answered /_health and has not exited
	buildOut string   // output of the last build when it failed
	exitOut  string   // output of a child that exited by itself
}

func newDevSup(childAddr string, roots, files []string) *devSup {
	tok := make([]byte, 32)
	rand.Read(tok)
	s := &devSup{childAddr: childAddr, roots: roots, files: files, interval: devPoll, log: os.Stderr,
		token: hex.EncodeToString(tok), restartReq: make(chan struct{}, 1)}
	target := &url.URL{Scheme: "http", Host: childAddr}
	s.proxy = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host // sites are found by host
			pr.SetXForwarded()
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) { s.down(w, r) },
	}
	return s
}

func (s *devSup) logf(format string, args ...any) {
	fmt.Fprintf(s.log, "openholm dev: "+format+"\n", args...)
}

// Handler serves the live-reload routes itself and proxies the rest to the child.
func (s *devSup) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/_dev/events":
			s.events(w, r)
		case "/_dev/live.js":
			h := w.Header()
			h.Set("Content-Type", "text/javascript; charset=utf-8")
			h.Set("Cache-Control", "no-cache")
			io.WriteString(w, devLiveJS)
		case "/_dev/notify":
			s.notify(w, r)
		default:
			s.mu.Lock()
			up := s.up
			s.mu.Unlock()
			if !up {
				s.down(w, r)
				return
			}
			s.proxy.ServeHTTP(w, r)
		}
	})
}

// down answers while no child serves: the overlay page for a browser, a plain 503 for anything else.
func (s *devSup) down(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	buildOut, exitOut := s.buildOut, s.exitOut
	s.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	if !strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Error(w, "openholm dev: the server is not running (starting, or the build failed)", http.StatusServiceUnavailable)
		return
	}
	title, text := "Starting…", "The page reloads when the server is up."
	switch {
	case buildOut != "":
		title, text = "Build failed", buildOut
	case exitOut != "":
		title, text = "The server stopped", exitOut
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusServiceUnavailable)
	fmt.Fprintf(w, devOverlayPage, html.EscapeString(title), html.EscapeString(title), html.EscapeString(text))
}

// events is the live-reload channel (SSE). A new connection first gets "hello" with the state ("up" or "down":
// an overlay page reloads on "up") and, when the last build failed while the old child still serves, its "error".
func (s *devSup) events(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	ch, unsub := s.hub.sub()
	defer unsub()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	io.WriteString(w, "retry: 1000\n\n")
	s.mu.Lock()
	up, buildOut := s.up, s.buildOut
	s.mu.Unlock()
	state := "down"
	if up {
		state = "up"
	}
	writeSSE(w, devEvent{"hello", state})
	if up && buildOut != "" {
		writeSSE(w, devEvent{"error", buildFailed(buildOut)})
	}
	fl.Flush()
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			writeSSE(w, ev)
		case <-ping.C:
			io.WriteString(w, ": ping\n\n")
		}
		fl.Flush()
	}
}

// sameOriginPath reports whether u is a path on this origin: "/x", not "//host/x" or "/\\host/x" (which browsers
// read as another host).
func sameOriginPath(u string) bool {
	return strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//") && !strings.HasPrefix(u, "/\\")
}

func writeSSE(w io.Writer, ev devEvent) {
	var b strings.Builder
	b.WriteString("event: " + ev.name + "\n")
	for _, line := range strings.Split(strings.ReplaceAll(ev.data, "\r", ""), "\n") {
		b.WriteString("data: " + line + "\n") // an empty data line still dispatches the event
	}
	b.WriteString("\n")
	io.WriteString(w, b.String())
}

// notify takes an event from the child and sends it to the browsers. Only the child may post: loopback, the run's
// token, no Origin (a browser page always sends one on a POST) and a JSON body (no simple form post).
func (s *devSup) notify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	tok := r.Header.Get(devTokenHeader)
	if ip == nil || !ip.IsLoopback() || r.Header.Get("Origin") != "" ||
		subtle.ConstantTimeCompare([]byte(tok), []byte(s.token)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		http.Error(w, "want application/json", http.StatusUnsupportedMediaType)
		return
	}
	var in struct{ Event, Data string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil || !devEvents[in.Event] {
		http.Error(w, `want {"event": "reload"|"css"|"error"|"restart", "data": "..."}`, http.StatusBadRequest)
		return
	}
	if in.Event == "css" && !sameOriginPath(in.Data) {
		http.Error(w, "css: want a path on this site", http.StatusBadRequest)
		return
	}
	if in.Event == "restart" {
		select {
		case s.restartReq <- struct{}{}:
		default: // one is pending already
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.hub.send(devEvent{in.Event, in.Data})
	w.WriteHeader(http.StatusNoContent)
}

// run builds and starts the child, then polls the watched files until ctx ends; the child is stopped on return.
func (s *devSup) run(ctx context.Context) {
	buildSig, allSig := devScan(s.roots, s.files, s.skip)
	s.rebuild(ctx)
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			s.mu.Lock()
			c := s.child
			s.child, s.up = nil, false
			s.mu.Unlock()
			if c != nil {
				c.Stop(devStopWait)
			}
			return
		case <-s.restartReq:
			s.logf("restarting (theme registrations changed)")
			s.restart(ctx)
			continue
		case <-t.C:
		}
		b, all := devScan(s.roots, s.files, s.skip)
		switch {
		case b != buildSig:
			buildSig, allSig = b, all
			s.rebuild(ctx)
		case all != allSig:
			allSig = all
			// A child that stopped by itself (a theme that fails to load, say) gets another try on any change.
			s.mu.Lock()
			retry := s.child == nil && s.exitOut != "" && s.buildOut == ""
			s.mu.Unlock()
			if retry {
				s.restart(ctx)
			}
		}
	}
}

// rebuild builds; on success it restarts the child, on failure the old child keeps serving and the browsers get
// the compiler output.
func (s *devSup) rebuild(ctx context.Context) {
	s.logf("building")
	t0 := time.Now()
	out, err := s.build(ctx)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		if strings.TrimSpace(out) == "" {
			out = err.Error()
		}
		s.mu.Lock()
		s.buildOut = out
		s.mu.Unlock()
		s.logf("build failed:\n%s", out)
		s.hub.send(devEvent{"error", buildFailed(out)})
		return
	}
	s.mu.Lock()
	s.buildOut = ""
	s.mu.Unlock()
	s.logf("built in %s", time.Since(t0).Round(time.Millisecond))
	s.restart(ctx)
}

func buildFailed(out string) string { return "Build failed\n\n" + out }

// restart stops the child, starts a new one, waits for its /_health and tells the browsers to reload.
func (s *devSup) restart(ctx context.Context) {
	t0 := time.Now()
	s.mu.Lock()
	old := s.child
	s.child, s.up, s.exitOut = nil, false, ""
	s.mu.Unlock()
	if old != nil {
		old.Stop(devStopWait)
	}
	c, err := s.start(ctx)
	if err != nil {
		s.childExited(nil, "start: "+err.Error())
		return
	}
	s.mu.Lock()
	s.child = c
	s.mu.Unlock()
	go func() {
		<-c.Done()
		s.childExited(c, c.Output())
	}()
	if err := s.waitHealthy(ctx, c); err != nil {
		if ctx.Err() == nil {
			s.logf("%v", err)
		}
		return
	}
	s.mu.Lock()
	ok := s.child == c
	s.up = ok
	s.mu.Unlock()
	if ok {
		s.logf("server up in %s", time.Since(t0).Round(time.Millisecond))
		s.hub.send(devEvent{"reload", ""})
	}
}

// childExited records that c (nil: the start failed) is gone, unless it was stopped on purpose.
func (s *devSup) childExited(c devChild, out string) {
	s.mu.Lock()
	if c != nil && s.child != c {
		s.mu.Unlock()
		return // stopped by restart or run
	}
	s.child, s.up = nil, false
	if strings.TrimSpace(out) == "" {
		out = "(no output)"
	}
	s.exitOut = out
	s.mu.Unlock()
	s.logf("the server stopped; it starts again on the next change")
	s.hub.send(devEvent{"error", "The server stopped\n\n" + out})
}

func (s *devSup) waitHealthy(ctx context.Context, c devChild) error {
	client := &http.Client{Timeout: time.Second}
	u := "http://" + s.childAddr + "/_health"
	deadline := time.After(devHealthWait)
	for {
		req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
		if res, err := client.Do(req); err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.Done():
			return errors.New("the server exited before it was up")
		case <-deadline:
			return fmt.Errorf("the server did not answer %s within %s", u, devHealthWait)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// devScan fingerprints (path, mtime, size) the files that rebuild and, for a retry after the child stopped, all
// files. Every file under a root rebuilds: modules embed templates, strings, migrations and scripts. Except: the
// non-Go files of a theme dir (it has theme.json; the dev theme reload reads them from source) and of a JS project
// (it has package.json; Vite owns the admin), *_test.go, dot files and editor backups (swap files, .DS_Store, agent
// notes), and below devSkipDirs and the skip paths nothing at all. Go files (*.go, go.mod, go.work) rebuild inside a
// theme or a JS project too: theme and admin Go code is compiled in.
func devScan(roots, files []string, skip map[string]bool) (buildSig, allSig uint64) {
	b, all := fnv.New64a(), fnv.New64a()
	add := func(path string, info fs.FileInfo, quiet bool) {
		line := fmt.Sprintf("%s\x00%d\x00%d\n", path, info.ModTime().UnixNano(), info.Size())
		all.Write([]byte(line))
		if devRebuilds(info.Name(), quiet) {
			b.Write([]byte(line))
		}
	}
	for _, root := range roots {
		quiet := "" // the theme or JS project dir being walked, if any
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // gone meanwhile, or unreadable: skip
			}
			if quiet != "" && !strings.HasPrefix(path, quiet+string(filepath.Separator)) {
				quiet = ""
			}
			if d.IsDir() {
				if path != root && (devSkipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".") || skip[path]) {
					return filepath.SkipDir
				}
				if quiet == "" && (devHas(path, "theme.json") || devHas(path, "package.json")) {
					quiet = path
				}
				return nil
			}
			if info, err := d.Info(); err == nil && info.Mode().IsRegular() {
				add(path, info, quiet != "")
			}
			return nil
		})
	}
	for _, f := range files {
		if info, err := os.Stat(f); err == nil {
			add(f, info, false)
		}
	}
	return b.Sum64(), all.Sum64()
}

// devRebuilds reports whether a change to the file name rebuilds; quiet: it is inside a theme or a JS project.
func devRebuilds(name string, quiet bool) bool {
	switch {
	case strings.HasPrefix(name, ".") || strings.HasSuffix(name, "~") || strings.HasSuffix(name, "_test.go"):
		return false
	case strings.HasSuffix(name, ".go") || name == "go.mod" || name == "go.work":
		return true
	}
	return !quiet
}

func devHas(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

// devWorkRoots are the "use" dirs of the go.work file (and the file itself); without one, the current dir.
func devWorkRoots(gowork, cwd string) (roots, files []string, err error) {
	if gowork == "" || gowork == "off" {
		return []string{cwd}, nil, nil
	}
	b, err := os.ReadFile(gowork)
	if err != nil {
		return nil, nil, err
	}
	wf, err := modfile.ParseWork(gowork, b, nil)
	if err != nil {
		return nil, nil, err
	}
	for _, u := range wf.Use {
		dir := u.Path
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(filepath.Dir(gowork), dir)
		}
		roots = append(roots, filepath.Clean(dir))
	}
	return roots, []string{gowork}, nil
}

// devEvent is one live-reload event: reload, css <url>, error <text> (and hello <state> to a new connection).
type devEvent struct{ name, data string }

// devHub fans the events out to the open /_dev/events connections; a slow one misses events.
type devHub struct {
	mu   sync.Mutex
	subs map[chan devEvent]struct{}
}

func (h *devHub) sub() (chan devEvent, func()) {
	ch := make(chan devEvent, 16)
	h.mu.Lock()
	if h.subs == nil {
		h.subs = map[chan devEvent]struct{}{}
	}
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

func (h *devHub) send(ev devEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// execChild is the child process.
type execChild struct {
	cmd  *exec.Cmd
	done chan struct{}
	tail *tailBuffer
}

func (c *execChild) Done() <-chan struct{} { return c.done }
func (c *execChild) Output() string        { return c.tail.String() }

func (c *execChild) Stop(wait time.Duration) {
	c.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-c.done:
	case <-time.After(wait):
		c.cmd.Process.Kill()
		<-c.done
	}
}

// tailBuffer keeps the last bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	b   []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if over := len(t.b) - t.max; over > 0 {
		t.b = slices.Clone(t.b[over:])
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

// runDev is the "dev" command: the supervisor on cfg.Addr until SIGINT/SIGTERM.
// Dev only: inside the dev container it listens on all interfaces (cfg.Addr ":8080"), because Docker
// publishes the port only on the host's 127.0.0.1.
func runDev(ctx context.Context, cfg config.Config, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("dev: unexpected arguments %q", args)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	data, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return err
	}
	bin := filepath.Join(data, "dev", "openholm-dev")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		return err
	}
	gowork := os.Getenv("GOWORK")
	if gowork == "" {
		if out, err := exec.CommandContext(ctx, "go", "env", "GOWORK").Output(); err == nil {
			gowork = strings.TrimSpace(string(out))
		}
	}
	roots, files, err := devWorkRoots(gowork, cwd)
	if err != nil {
		return fmt.Errorf("dev: go.work: %w", err)
	}
	_, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return fmt.Errorf("dev: addr %q: %w", cfg.Addr, err)
	}
	notifyURL := "http://" + net.JoinHostPort("127.0.0.1", port) + "/_dev/notify"

	s := newDevSup(devChildAddr, roots, files)
	// Skipped: the data dir by its path (whatever its name; the child writes there all the time), and the
	// installation's backups/ and bin/.
	s.skip = map[string]bool{data: true, filepath.Join(cwd, "backups"): true, filepath.Join(cwd, "bin"): true}
	s.build = func(ctx context.Context) (string, error) {
		cmd := exec.CommandContext(ctx, "go", "build", "-o", bin, "./cmd/server") // GOFLAGS, GOWORK come from the env
		cmd.Dir = cwd
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	s.start = func(context.Context) (devChild, error) {
		// Not tied to ctx: the child gets SIGTERM from Stop, not a kill.
		cmd := exec.Command(bin, "serve")
		cmd.Dir = cwd
		cmd.Env = append(os.Environ(), "OPENHOLM_ADDR="+devChildAddr, "OPENHOLM_DEV=1", "OPENHOLM_DEV_CHILD=1", "OPENHOLM_DEV_NOTIFY="+notifyURL, "OPENHOLM_DEV_TOKEN="+s.token)
		tail := &tailBuffer{max: devTailBytes}
		cmd.Stdout = os.Stdout
		cmd.Stderr = io.MultiWriter(os.Stderr, tail)
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		c := &execChild{cmd: cmd, done: make(chan struct{}), tail: tail}
		go func() { cmd.Wait(); close(c.done) }()
		return c, nil
	}

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	slog.Info("openholm dev listening", "addr", ln.Addr().String(), "child", devChildAddr, "watching", roots)
	s.run(ctx)         // returns once ctx ends, with the child stopped
	return srv.Close() // the event streams never end by themselves
}

// devNotify tells the openholm dev supervisor about a change, so the browsers reload or swap a stylesheet; outside a
// openholm dev child it does nothing. Best effort: a failure is logged.
func devNotify(event, data string) {
	u := os.Getenv("OPENHOLM_DEV_NOTIFY")
	if os.Getenv("OPENHOLM_DEV_CHILD") != "1" || u == "" {
		return
	}
	body, _ := json.Marshal(map[string]string{"event": event, "data": data})
	req, err := http.NewRequest(http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		slog.Warn("openholm dev notify", "event", event, "err", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(devTokenHeader, os.Getenv("OPENHOLM_DEV_TOKEN"))
	client := &http.Client{Timeout: 2 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		slog.Warn("openholm dev notify", "event", event, "err", err)
		return
	}
	res.Body.Close()
}

// injectDevScript puts the live-reload script before the last </body> (else at the end).
func injectDevScript(page []byte) []byte {
	i := lastIndexFold(page, "</body")
	if i < 0 {
		i = len(page)
	}
	return slices.Insert(page, i, []byte(devScriptTag)...)
}

// devOverlayPage: title, heading, text.
const devOverlayPage = `<!doctype html>
<html data-openholm-dev="down"><head><meta charset="utf-8"><title>openholm dev: %s</title>
<style>body{margin:0;font:14px/1.5 system-ui,sans-serif;background:#1e1e1e;color:#eee}
h1{margin:0;padding:16px 24px;font-size:18px;background:#b3261e;color:#fff}
pre{margin:0;padding:16px 24px;font:13px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace;white-space:pre-wrap}</style>
</head><body><h1>%s</h1><pre>%s</pre>` + devScriptTag + `</body></html>
`

// devLiveJS reloads the page on "reload", swaps a stylesheet on "css" (reloads when none matches) and shows the
// text of "error" over the page. EventSource fires "error" without data on a lost connection too; only a message
// with data counts. On load it shows what the page carries (#openholm-dev-page): the theme's reload error in the
// same box, the page's deprecation warnings in a small bar.
const devLiveJS = `(function () {
  if (window.__openholmDev) return;
  window.__openholmDev = true;
  var down = document.documentElement.getAttribute("data-openholm-dev") === "down";
  var box;
  var assetError = /^Theme "[^"]*" assets: /; // the child's asset build error (App.refreshAssets)
  function hide() { if (box) { box.remove(); box = null; } }
  function show(text) {
    if (!box) {
      box = document.createElement("pre");
      box.setAttribute("style", "position:fixed;z-index:2147483647;left:16px;right:16px;bottom:16px;max-height:60vh;overflow:auto;margin:0;padding:12px 16px;border-radius:6px;background:#1e1e1e;color:#eee;border-left:6px solid #b3261e;font:13px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace;white-space:pre-wrap;box-shadow:0 4px 24px rgba(0,0,0,.4);cursor:pointer");
      box.title = "Click to hide";
      box.onclick = hide;
      document.body.appendChild(box);
    }
    box.textContent = text;
  }
  function bar(lines) {
    var b = document.createElement("div");
    b.setAttribute("style", "position:fixed;z-index:2147483646;left:0;right:0;top:0;padding:4px 12px;background:#fff6e0;color:#5c3d00;border-bottom:1px solid #e0b450;font:12px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace;white-space:pre-wrap;cursor:pointer");
    b.title = "Click to hide";
    b.textContent = lines.join("\n");
    b.onclick = function () { b.remove(); };
    document.body.appendChild(b);
  }
  var info = document.getElementById("openholm-dev-page");
  if (info) {
    try {
      var d = JSON.parse(info.textContent);
      if (d.error) show(d.error);
      if (d.warnings && d.warnings.length) bar(d.warnings);
    } catch (err) {}
  }
  function base(u) {
    return new URL(u, location.href).pathname.replace(/\.[0-9a-f]{10}(\.[^./]+)$/, "$1");
  }
  var es = new EventSource("/_dev/events");
  es.addEventListener("hello", function (e) { if (down && e.data === "up") location.reload(); });
  es.addEventListener("reload", function () { location.reload(); });
  es.addEventListener("css", function (e) {
    if (new URL(e.data, location.href).origin !== location.origin) return; // only this site's stylesheets
    if (box && assetError.test(box.textContent)) hide(); // the stylesheets built again: an asset error is fixed
    var want = base(e.data), found = false;
    document.querySelectorAll('link[rel~="stylesheet"]').forEach(function (l) {
      // The integrity value is the old file's: the new one would be refused with it.
      if (base(l.href) === want) { l.removeAttribute("integrity"); l.href = e.data; found = true; }
    });
    if (!found) location.reload();
  });
  es.addEventListener("error", function (e) {
    if (typeof e.data !== "string") return;
    if (down) location.reload(); // the overlay page shows the newest text
    else show(e.data);
  });
})();
`
