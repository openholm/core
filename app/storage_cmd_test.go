package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"openholm.com/core/config"
	"openholm.com/core/media/storage"
)

func TestPublicBaseLocal(t *testing.T) {
	logs := quietLogs(t)
	s3 := config.S3Config{PublicURL: "https://media.site.test", Prefix: "openholm/"}
	for _, st := range []string{"local", ""} {
		logs.Reset()
		if got := publicBase(config.Config{Storage: st, S3: s3}); got != "" {
			t.Errorf("storage %q: %q", st, got)
		}
		if !strings.Contains(logs.String(), "level=WARN") || !strings.Contains(logs.String(), "s3.public_url") {
			t.Errorf("storage %q: log %q", st, logs.String())
		}
	}

	logs.Reset()
	for _, c := range []struct{ storage, url, prefix, want string }{
		{"s3", "https://media.site.test", "openholm/", "https://media.site.test/openholm"},
		{"s3", "https://media.site.test", "/a/b", "https://media.site.test/a/b"},
		{"s3", "https://media.site.test", "", "https://media.site.test"},
		{"s3", "", "openholm/", ""},
		{"local", "", "openholm/", ""},
	} {
		if got := publicBase(config.Config{Storage: c.storage, S3: config.S3Config{PublicURL: c.url, Prefix: c.prefix}}); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
	if logs.Len() != 0 {
		t.Errorf("log %q", logs.String())
	}
}

// storageApp is an app with storage local and S3 settings whose bucket is m.
func storageApp(t *testing.T, m *storage.Memory) (*App, *bytes.Buffer) {
	t.Helper()
	a, out, _ := newApp(t)
	a.cfg.S3 = config.S3Config{Endpoint: "https://acc.r2.example.com", Bucket: "files", Region: "auto", AccessKey: "AKIDENT", SecretKey: "SEKRET", Prefix: "openholm/"}
	a.newS3 = func(cfg config.S3Config) (storage.Driver, error) {
		if cfg != a.cfg.S3 {
			t.Errorf("driver made with %+v", cfg)
		}
		return m, nil
	}
	return a, out
}

// publicHost serves the objects of m under /openholm/ with their Content-Type and Cache-Control.
func publicHost(t *testing.T, m *storage.Memory) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, ok := strings.CutPrefix(r.URL.Path, "/openholm/")
		rc, err := m.Open(r.Context(), key)
		if !ok || err != nil {
			http.NotFound(w, r)
			return
		}
		defer rc.Close()
		o := m.Options(key)
		w.Header().Set("Content-Type", o.MIME)
		w.Header().Set("Cache-Control", o.CacheControl)
		io.Copy(w, rc)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// noObjects fails when m still holds an object.
func noObjects(t *testing.T, m *storage.Memory) {
	t.Helper()
	m.Fail = nil
	if err := m.List(context.Background(), func(o storage.Object) error { t.Errorf("left in the bucket: %s", o.Key); return nil }); err != nil {
		t.Error(err)
	}
}

func noKeys(t *testing.T, texts ...string) {
	t.Helper()
	for _, s := range texts {
		if strings.Contains(s, "AKIDENT") || strings.Contains(s, "SEKRET") {
			t.Errorf("output shows a key: %q", s)
		}
	}
}

func TestStorageTestOK(t *testing.T) {
	m := storage.NewMemory()
	a, out := storageApp(t, m)
	var keys []string
	var put storage.PutOptions
	m.Fail = func(op, key string) error {
		if op == "delete" {
			put = m.Options(key)
		}
		keys = append(keys, op+" "+key)
		return nil
	}
	if err := runCmd(a, "", "storage", "test"); err != nil {
		t.Fatal(err)
	}
	noObjects(t, m)
	noKeys(t, out.String())
	for _, want := range []string{"endpoint acc.r2.example.com, bucket files, prefix openholm/\n", "put .probe/", "read back: ok\n", "missing key: ok\n", "list: ok\n", "public URL: not set\n", "delete: ok\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q, want %q", out.String(), want)
		}
	}
	if len(keys) == 0 || !regexp.MustCompile(`^put \.probe/[0-9a-f]{16}$`).MatchString(keys[0]) {
		t.Errorf("calls %q", keys)
	}
	if put.CacheControl != storage.CacheNone || put.MIME == "" {
		t.Errorf("probe options %+v", put)
	}

	// With a public URL the probe is fetched there too, also while storage is local.
	srv := publicHost(t, m)
	a, out = storageApp(t, m)
	a.cfg.S3.PublicURL = srv.URL
	if err := runCmd(a, "", "storage", "test"); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	noObjects(t, m)
	if !regexp.MustCompile(`(?m)^public ` + regexp.QuoteMeta(srv.URL) + `/openholm/\.probe/[0-9a-f]{16}: 200 OK, Content-Type "text/plain", Cache-Control "no-store"$`).MatchString(out.String()) {
		t.Errorf("output %q", out.String())
	}
}

func TestStorageTestPublic404(t *testing.T) {
	m := storage.NewMemory()
	a, out := storageApp(t, m)
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	a.cfg.S3.PublicURL = srv.URL
	err := runCmd(a, "", "storage", "test")
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(out.String(), ": 404 Not Found, ") || !strings.Contains(out.String(), "delete: ok\n") {
		t.Errorf("output %q", out.String())
	}
	noObjects(t, m)
	noKeys(t, out.String(), err.Error())

	// A host that answers 200 with something else (a parked domain), or redirects, is not the bucket.
	for name, h := range map[string]http.HandlerFunc{
		"other body": func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "welcome") },
		"redirect":   func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/elsewhere", http.StatusFound) },
	} {
		srv := httptest.NewServer(h)
		a, _ := storageApp(t, m)
		a.cfg.S3.PublicURL = srv.URL
		if err := runCmd(a, "", "storage", "test"); err == nil {
			t.Errorf("%s accepted", name)
		}
		srv.Close()
		noObjects(t, m)
	}
	// So is a host that does not answer.
	a, _ = storageApp(t, m)
	a.cfg.S3.PublicURL = srv.URL
	srv.Close()
	if err := runCmd(a, "", "storage", "test"); err == nil {
		t.Error("a closed public host accepted")
	}
	noObjects(t, m)
}

func TestStorageTestDeletesProbeOnFailure(t *testing.T) {
	down := errors.New("bucket down")
	t.Run("read", func(t *testing.T) {
		m := storage.NewMemory()
		a, out := storageApp(t, m)
		m.Fail = func(op, _ string) error {
			if op == "open" {
				return down
			}
			return nil
		}
		err := runCmd(a, "", "storage", "test")
		if !errors.Is(err, down) || !strings.Contains(out.String(), "delete: ok\n") {
			t.Errorf("err = %v, output %q", err, out.String())
		}
		noObjects(t, m)
	})
	// A Put that reports an error may have stored the object all the same.
	t.Run("put", func(t *testing.T) {
		m := storage.NewMemory()
		a, _ := storageApp(t, m)
		a.newS3 = func(config.S3Config) (storage.Driver, error) { return lateFailPut{m, down}, nil }
		if err := runCmd(a, "", "storage", "test"); !errors.Is(err, down) {
			t.Errorf("err = %v", err)
		}
		noObjects(t, m)
	})
	t.Run("cancelled", func(t *testing.T) {
		m := storage.NewMemory()
		a, _ := storageApp(t, m)
		ctx, cancel := context.WithCancel(context.Background())
		m.Fail = func(op, _ string) error {
			if op == "open" {
				cancel()
			}
			return nil
		}
		if err := a.RunCommand(ctx, []string{"storage", "test"}); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
		noObjects(t, m)
	})
	t.Run("delete", func(t *testing.T) {
		m := storage.NewMemory()
		a, out := storageApp(t, m)
		m.Fail = func(op, _ string) error {
			if op == "delete" {
				return down
			}
			return nil
		}
		err := runCmd(a, "", "storage", "test")
		if !errors.Is(err, down) || !strings.Contains(err.Error(), ".probe/") || strings.Contains(out.String(), "delete: ok") {
			t.Errorf("err = %v, output %q; want the key that stayed", err, out.String())
		}
	})
}

// The token must tell a missing object from a refusal and list the prefix: the rest of the core needs both.
func TestStorageTestMissingAndList(t *testing.T) {
	denied := errors.New("Access Denied.")
	failOn := func(op string) func(string, string) error {
		return func(o, key string) error {
			if o == op {
				return denied
			}
			return nil
		}
	}
	t.Run("missing key refused", func(t *testing.T) {
		m := storage.NewMemory()
		a, out := storageApp(t, m)
		m.Fail = failOn("stat")
		err := runCmd(a, "", "storage", "test")
		if !errors.Is(err, denied) || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "the token cannot list or read the bucket") {
			t.Errorf("err = %v", err)
		}
		if !strings.Contains(out.String(), "delete: ok\n") || strings.Contains(out.String(), "missing key: ok") {
			t.Errorf("output %q", out.String())
		}
		noObjects(t, m)
		noKeys(t, out.String(), err.Error())
	})
	t.Run("missing key found", func(t *testing.T) {
		m := storage.NewMemory()
		a, _ := storageApp(t, m)
		a.newS3 = func(config.S3Config) (storage.Driver, error) { return allThere{m}, nil }
		if err := runCmd(a, "", "storage", "test"); err == nil || !strings.Contains(err.Error(), "never stored") {
			t.Errorf("err = %v", err)
		}
		noObjects(t, m)
	})
	t.Run("list refused", func(t *testing.T) {
		m := storage.NewMemory()
		a, out := storageApp(t, m)
		m.Fail = failOn("list")
		err := runCmd(a, "", "storage", "test")
		if !errors.Is(err, denied) || !strings.Contains(err.Error(), "list") || strings.Contains(out.String(), "list: ok") {
			t.Errorf("err = %v, output %q", err, out.String())
		}
		noObjects(t, m)
	})
	for _, n := range []int{0, 1, 3} {
		m := storage.NewMemory()
		a, out := storageApp(t, m)
		d := &lister{Memory: m, n: n}
		a.newS3 = func(config.S3Config) (storage.Driver, error) { return d, nil }
		if err := runCmd(a, "", "storage", "test"); err != nil || d.seen != min(n, 1) || !strings.Contains(out.String(), "list: ok\n") {
			t.Errorf("%d objects: err = %v after %d, output %q", n, err, d.seen, out.String())
		}
	}
	t.Run("no prefix", func(t *testing.T) {
		m := storage.NewMemory()
		a, out := storageApp(t, m)
		a.cfg.S3.Prefix = "/"
		m.Fail = failOn("list")
		if err := runCmd(a, "", "storage", "test"); err != nil || !strings.Contains(out.String(), "list: not tried, no prefix\n") {
			t.Errorf("err = %v, output %q", err, out.String())
		}
	})
}

// allThere finds every key.
type allThere struct{ *storage.Memory }

func (allThere) Stat(context.Context, string) (int64, error) { return 1, nil }

// lister lists n objects and counts those it gave.
type lister struct {
	*storage.Memory
	n, seen int
}

func (d *lister) List(_ context.Context, fn func(storage.Object) error) error {
	for d.seen < d.n {
		d.seen++
		if err := fn(storage.Object{Key: "1/x"}); err != nil {
			return err
		}
	}
	return nil
}

// lateFailPut stores the object, then reports err.
type lateFailPut struct {
	*storage.Memory
	err error
}

func (d lateFailPut) Put(ctx context.Context, key string, r io.Reader, size int64, o storage.PutOptions) error {
	if err := d.Memory.Put(ctx, key, r, size, o); err != nil {
		return err
	}
	return d.err
}

func TestStorageTestNeedsSettings(t *testing.T) {
	m := storage.NewMemory()
	for name, drop := range map[string]func(*config.S3Config){
		"endpoint":   func(c *config.S3Config) { c.Endpoint = "" },
		"bucket":     func(c *config.S3Config) { c.Bucket = "" },
		"access_key": func(c *config.S3Config) { c.AccessKey = "" },
		"secret_key": func(c *config.S3Config) { c.SecretKey = "" },
	} {
		a, out := storageApp(t, m)
		drop(&a.cfg.S3)
		err := runCmd(a, "", "storage", "test")
		if err == nil || !strings.Contains(err.Error(), "s3."+name) || out.String() != "" {
			t.Errorf("no %s: err = %v, output %q", name, err, out.String())
		}
	}
	// A prefix is not needed to try the settings.
	a, out := storageApp(t, m)
	a.cfg.S3.Prefix = ""
	if err := runCmd(a, "", "storage", "test"); err != nil || !strings.Contains(out.String(), "prefix (none)") {
		t.Errorf("no prefix: %v, output %q", err, out.String())
	}
	a, _ = storageApp(t, m)
	if err := runCmd(a, "", "storage", "test", "extra"); err == nil {
		t.Error("an argument accepted")
	}
	noObjects(t, m)
}
