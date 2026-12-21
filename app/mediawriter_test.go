package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/module"
)

// writerMod keeps the core's media writer.
type writerMod struct{ w module.MediaWriter }

func (m *writerMod) Info() module.Info { return module.Info{Name: "writer", Version: "0.1.0"} }
func (m *writerMod) Register(r module.Registrar) error {
	m.w = r.MediaWriter()
	return nil
}

func TestMediaWriterUpload(t *testing.T) {
	ctx := context.Background()
	png := pngOfSize(t, 8, 6, 3)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/img/from-url.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(pngOfSize(t, 5, 4, 7))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	m := &writerMod{}
	a, _, _ := newApp(t, m)
	// The test server is on loopback: the client the writer fetches with allows loopback and trusts its certificate.
	allow := func(addr netip.Addr) bool { return addr.IsLoopback() || media.PublicAddr(addr) }
	a.fetchURL = media.NewURLClient(allow, srv.Client().Transport.(*http.Transport).TLSClientConfig)
	var uploaded atomic.Int32
	a.events.Subscribe(events.MediaUploaded, 0, func(context.Context, events.Event) { uploaded.Add(1) })

	s := createSite(t, a, "w.localhost", "t")
	other := createSite(t, a, "o.localhost", "t")

	pid, dup, err := m.w.Upload(ctx, s.ID, "pic.png", bytes.NewReader(png), 0)
	if err != nil || dup || !media.ValidPID(pid) {
		t.Fatalf("Upload = %q %v %v", pid, dup, err)
	}
	if n := uploaded.Load(); n != 1 {
		t.Errorf("media.uploaded after a new file = %d, want 1", n)
	}
	pid2, dup, err := m.w.Upload(ctx, s.ID, "again.png", bytes.NewReader(png), 0)
	if err != nil || !dup || pid2 != pid {
		t.Fatalf("same bytes = %q %v %v, want %q true nil", pid2, dup, err, pid)
	}
	if n := uploaded.Load(); n != 1 {
		t.Errorf("media.uploaded after a duplicate = %d, want still 1", n)
	}
	if _, _, err := m.w.Upload(ctx, s.ID, "big.png", io.LimitReader(zeros{}, 33<<20), 0); !errors.Is(err, media.ErrTooLarge) {
		t.Errorf("33 MiB = %v, want ErrTooLarge", err)
	}

	body, name, err := m.w.Open(ctx, s.ID, pid)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(body)
	body.Close()
	if err != nil || name != "pic.png" || !bytes.Equal(got, png) {
		t.Errorf("Open = %d bytes %q %v, want the %d bytes of pic.png", len(got), name, err, len(png))
	}
	if _, _, err := m.w.Open(ctx, other.ID, pid); !errors.Is(err, media.ErrNotFound) {
		t.Errorf("Open of another site's file = %v, want ErrNotFound", err)
	}
	if _, _, err := m.w.Open(ctx, s.ID, "000000000000"); !errors.Is(err, media.ErrNotFound) {
		t.Errorf("Open of an unknown file = %v, want ErrNotFound", err)
	}

	// From a URL: stored under the last path segment, credited with the host in every language of the site.
	fpid, dup, err := m.w.FromURL(ctx, s.ID, srv.URL+"/img/from-url.png", 0)
	if err != nil || dup || !media.ValidPID(fpid) {
		t.Fatalf("FromURL = %q %v %v", fpid, dup, err)
	}
	if n := uploaded.Load(); n != 2 {
		t.Errorf("media.uploaded after FromURL = %d, want 2", n)
	}
	it, err := a.media.Get(ctx, s.ID, fpid)
	if err != nil || it.Name != "from-url.png" {
		t.Errorf("file from a URL = %+v %v", it, err)
	}
	var credit string
	if err := a.db.QueryRowContext(ctx, `SELECT credit FROM core_media_text WHERE media_id = ? AND locale = 'en'`, it.ID).Scan(&credit); err != nil {
		t.Fatal(err)
	}
	if want := strings.Split(strings.TrimPrefix(srv.URL, "https://"), ":")[0]; credit != want {
		t.Errorf("credit = %q, want %q", credit, want)
	}
	if p, dup, err := m.w.FromURL(ctx, s.ID, srv.URL+"/img/from-url.png", 0); err != nil || !dup || p != fpid {
		t.Errorf("FromURL again = %q %v %v, want %q true nil", p, dup, err, fpid)
	}
	if n := uploaded.Load(); n != 2 {
		t.Errorf("media.uploaded after a duplicate from a URL = %d, want still 2", n)
	}
	if _, _, err := m.w.FromURL(ctx, s.ID, "http://"+strings.TrimPrefix(srv.URL, "https://")+"/img/from-url.png", 0); !errors.Is(err, media.ErrURLRefused) {
		t.Errorf("http:// = %v, want ErrURLRefused", err)
	}
	if _, _, err := m.w.FromURL(ctx, s.ID, "https://10.0.0.1/x.png", 0); !errors.Is(err, media.ErrURLRefused) {
		t.Errorf("private address = %v, want ErrURLRefused", err)
	}
	if _, _, err := m.w.FromURL(ctx, s.ID, srv.URL+"/missing.png", 0); !errors.Is(err, media.ErrURLFailed) {
		t.Errorf("404 = %v, want ErrURLFailed", err)
	}

	// A trashed file is not there to read.
	if _, _, err := a.media.Trash(ctx, s.ID, pid); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.w.Open(ctx, s.ID, pid); !errors.Is(err, media.ErrNotFound) {
		t.Errorf("Open of a trashed file = %v, want ErrNotFound", err)
	}
}

// zeros reads an endless run of zero bytes.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }
