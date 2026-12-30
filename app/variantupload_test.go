package app

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"openholm.com/core/config"
	"openholm.com/core/events"
	"openholm.com/core/jobs"
	"openholm.com/core/module"
	"openholm.com/core/rendercache"
	"openholm.com/core/site"
)

// fakeS3 is a bucket behind the S3 driver. refuse, when set, says whether a request is refused; it runs before it.
type fakeS3 struct {
	refuse func(method, path string) bool

	mu      sync.Mutex
	objects map[string][]byte
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.refuse != nil && f.refuse(r.Method, r.URL.Path) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	switch r.Method {
	case http.MethodPut:
		// Read without the lock: a copy reads its source from here too.
		body, err := signedBody(r)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.objects[r.URL.Path] = body
		f.mu.Unlock()
		w.Header().Set("ETag", `"x"`)
	case http.MethodDelete:
		f.mu.Lock()
		delete(f.objects, r.URL.Path)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		f.mu.Lock()
		body, ok := f.objects[r.URL.Path]
		f.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("ETag", `"x"`)
		http.ServeContent(w, r, "", time.Unix(1, 0), bytes.NewReader(body))
	}
}

// signedBody is the body of a PUT, which over plain http comes in signed chunks.
func signedBody(r *http.Request) ([]byte, error) {
	if !strings.HasPrefix(r.Header.Get("X-Amz-Content-Sha256"), "STREAMING-") {
		return io.ReadAll(r.Body)
	}
	var out bytes.Buffer
	in := bufio.NewReader(r.Body)
	for {
		head, err := in.ReadString('\n')
		if err != nil {
			return nil, err
		}
		hexLen, _, _ := strings.Cut(head, ";")
		n, err := strconv.ParseInt(hexLen, 16, 64)
		if err != nil || n == 0 {
			return out.Bytes(), err
		}
		if _, err := io.CopyN(&out, in, n); err != nil {
			return nil, err
		}
		if _, err := in.Discard(2); err != nil {
			return nil, err
		}
	}
}

// shotMod serves /shot/{pid}, a page tagged media:<pid> with a cached fragment, and counts both renders.
type shotMod struct{ pages, fragments int }

func (m *shotMod) Info() module.Info { return module.Info{Name: "shot", Version: "0.1.0"} }
func (m *shotMod) Register(r module.Registrar) error {
	r.Preset("shot", "fit 400x webp q75")
	r.TemplateFuncs(template.FuncMap{"shotRun": func() int { m.fragments++; return m.fragments }})
	r.Templates(fstest.MapFS{"shot.html": {Data: []byte(
		`{{define "shot"}}<!doctype html><html><body>{{.Data}}{{cached "shot-f" . .Locale}}</body></html>{{end}}` +
			`{{define "shot-f"}}<footer>run {{shotRun}}</footer>{{end}}`)}})
	rd := r.Renderer()
	r.PublicRoute("GET", "/shot/{pid}", func(w http.ResponseWriter, req *http.Request) {
		m.pages++
		rendercache.Tag(req.Context(), "media:"+req.PathValue("pid"))
		rd.Render(w, req, 200, "shot", req.PathValue("pid"))
	})
	return nil
}

// uploadApp is an s3App with shotMod.
func uploadApp(t *testing.T) (*App, *shotMod, *fakeS3) {
	t.Helper()
	m := &shotMod{}
	a, bucket := s3App(t, m)
	return a, m, bucket
}

// s3App is an App with storage s3, a public URL, the admin on admin.localhost and the sites one.localhost and
// two.localhost.
func s3App(t *testing.T, mods ...module.Module) (*App, *fakeS3) {
	t.Helper()
	return s3AppCfg(t, "s3", "https://media.example.com", mods...)
}

// s3AppCfg is s3App with another storage and public URL.
func s3AppCfg(t *testing.T, storage, publicURL string, mods ...module.Module) (*App, *fakeS3) {
	t.Helper()
	quietLogs(t)
	bucket := &fakeS3{objects: map[string][]byte{}}
	srv := httptest.NewServer(bucket)
	t.Cleanup(srv.Close)
	cfg := themeCfg(t)
	cfg.AdminHost = "admin.localhost"
	cfg.Storage = storage
	cfg.S3 = config.S3Config{Endpoint: srv.URL, Bucket: "files", Region: "auto", AccessKey: "AK", SecretKey: "SK", Prefix: "openholm/",
		PathStyle: true, PublicURL: publicURL}
	a, err := New(context.Background(), cfg, append(mods, testdataTheme())...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	if err := a.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	createSite(t, a, "one.localhost", "t")
	createSite(t, a, "two.localhost", "t")
	return a, bucket
}

// A build queues one upload of its file; the run drops the pages that show the file and the fragments once, after the
// last variant, and not at all when it uploaded nothing.
func TestVariantUploadDropsPagesOnce(t *testing.T) {
	ctx := context.Background()
	a, m, bucket := uploadApp(t)
	s, _ := a.sites.ByHost(ctx, "one.localhost")
	it := uploadPNG(t, a, s.ID, 800, 500)
	var evs []string
	a.events.Subscribe("media.*", 0, func(_ context.Context, e events.Event) { evs = append(evs, e.Name) })
	run := jobs.Job{SiteID: s.ID, Payload: []byte(`{"pid":"` + it.PID + `"}`)}
	for range 2 { // the second finds nothing to build
		if err := a.variantsJob(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	rs := jobRows(t, a, jobVariantUpload)
	if len(rs) != 1 || rs[0].SiteID != s.ID || rs[0].Dedupe != it.PID || rs[0].Payload != string(run.Payload) || rs[0].Status != jobs.StatusQueued {
		t.Fatalf("upload rows = %+v, want one of %s", rs, it.PID)
	}

	recorded := func() (n int) {
		if err := a.db.QueryRow(`SELECT count(*) FROM core_media_variants`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	show := func() { get(a, "one.localhost", "/shot/"+it.PID) }
	want := func(what string, pages, fragments int) {
		t.Helper()
		show()
		if m.pages != pages || m.fragments != fragments {
			t.Errorf("%s: %d page and %d fragment renders, want %d and %d", what, m.pages, m.fragments, pages, fragments)
		}
	}
	other := func() { get(a, "one.localhost", "/shot/000000000000") }
	other()
	want("first", 2, 1)
	// A fragment of another site, seen through a page that is not cached.
	neighbour := func(path string) (renders int) {
		before := m.fragments
		get(a, "two.localhost", "/shot/"+path)
		return m.fragments - before
	}
	if neighbour("a") != 1 || neighbour("b") != 0 {
		t.Fatal("the fragment of the other site is not cached")
	}
	m.pages, m.fragments = 2, 1

	// The bucket refuses: nothing uploaded, nothing dropped, the run fails and runs again.
	bucket.refuse = func(method, _ string) bool { return method == http.MethodPut }
	if err := a.variantUploadJob(ctx, run); err == nil || recorded() != 0 {
		t.Errorf("refused: %v, %d rows", err, recorded())
	}
	want("refused", 2, 1)

	// It refuses the second: the one that went counts.
	puts := 0
	bucket.refuse = func(method, _ string) bool {
		if method == http.MethodPut {
			puts++
		}
		return puts > 1
	}
	if err := a.variantUploadJob(ctx, run); err == nil || recorded() != 1 {
		t.Errorf("second refused: %v, %d rows", err, recorded())
	}
	want("second refused", 3, 2)

	// The rest, the page shown between the uploads.
	puts = 0
	bucket.refuse = func(method, _ string) bool {
		if method == http.MethodPut {
			puts++
			show()
		}
		return false
	}
	if err := a.variantUploadJob(ctx, run); err != nil || puts < 2 || recorded() != puts+1 {
		t.Fatalf("%v after %d puts, %d rows", err, puts, recorded())
	}
	if m.pages != 3 {
		t.Errorf("a page was dropped between the uploads: %d renders", m.pages)
	}
	want("uploaded", 4, 3)
	if neighbour("c") != 1 {
		t.Error("the fragment of another site was kept")
	}
	m.pages, m.fragments = 4, 3
	other()
	if m.pages != 4 {
		t.Errorf("another file's page was dropped: %d renders", m.pages)
	}

	if err := a.variantUploadJob(ctx, run); err != nil {
		t.Fatal(err)
	}
	want("nothing to upload", 4, 3)
	if len(evs) != 0 || len(jobRows(t, a, jobVariants)) != 0 {
		t.Errorf("events %q, %d builds queued: an upload is no change of the file", evs, len(jobRows(t, a, jobVariants)))
	}
	if rec := get(a, "one.localhost", it.VariantURL("shot", a.sitePresets("t")["shot"], 400)); rec.Code != 200 {
		t.Errorf("an uploaded variant from the core = %d", rec.Code)
	}
	if n := len(jobRows(t, a, jobVariantUpload)); n != 1 {
		t.Errorf("a fetched variant queued an upload: %d rows", n)
	}
}

// A missing object found by a request drops the pages that link to it before the variant is built, not after its upload;
// the purge drops the pages of a file whose variants it removed.
func TestForgottenVariantDropsPages(t *testing.T) {
	ctx := context.Background()
	a, m, bucket := uploadApp(t)
	s, _ := a.sites.ByHost(ctx, "one.localhost")
	it := uploadPNG(t, a, s.ID, 800, 500)
	shot := a.sitePresets("t")["shot"]
	run := jobs.Job{SiteID: s.ID, Payload: []byte(`{"pid":"` + it.PID + `"}`)}
	if err := a.variantsJob(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := a.variantUploadJob(ctx, run); err != nil {
		t.Fatal(err)
	}
	show := func() int { get(a, "one.localhost", "/shot/"+it.PID); return m.pages }
	if show() != 1 || show() != 1 {
		t.Fatalf("%d renders", m.pages)
	}
	// The bucket does not answer: nothing changes.
	bucket.refuse = func(string, string) bool { return true }
	if rec := get(a, "one.localhost", it.VariantURL("shot", shot, 400)); rec.Code != 500 || show() != 1 {
		t.Errorf("bucket down: %d, %d renders", rec.Code, m.pages)
	}
	// The object is gone, and the original cannot be read, so nothing is built or uploaded.
	var key string
	if err := a.db.QueryRow(`SELECT object_key FROM core_media_variants WHERE name LIKE '%/400.%'`).Scan(&key); err != nil {
		t.Fatal(err)
	}
	bucket.mu.Lock()
	delete(bucket.objects, "/files/openholm/"+key)
	bucket.mu.Unlock()
	bucket.refuse = func(_, path string) bool { return strings.HasSuffix(path, it.StorageKey) }
	if rec := get(a, "one.localhost", it.VariantURL("shot", shot, 400)); rec.Code != 500 || show() != 2 {
		t.Errorf("missing object: %d, %d renders, want the page rendered again", rec.Code, m.pages)
	}

	bucket.refuse = nil
	if err := a.purgeMedia(ctx); err != nil || show() != 2 {
		t.Errorf("nothing to purge: %v, %d renders", err, m.pages)
	}
	if _, err := a.db.Exec(`INSERT INTO core_media_variants (media_id, name, object_key) VALUES (?, 'p/1.2.webp', 'old')`, it.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.purgeMedia(ctx); err != nil || show() != 3 {
		t.Errorf("purge: %v, %d renders, want the page rendered again", err, m.pages)
	}
}

// A file restored before its variants were uploaded has them on disk: nothing is built, its event queues the upload.
func TestRestoreQueuesUpload(t *testing.T) {
	ctx := context.Background()
	a, _, _ := uploadApp(t)
	s, _ := a.sites.ByHost(ctx, "one.localhost")
	it := uploadPNG(t, a, s.ID, 800, 500)
	run := jobs.Job{SiteID: s.ID, Payload: []byte(`{"pid":"` + it.PID + `"}`)}
	if err := a.variantsJob(ctx, run); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := a.media.Trash(ctx, s.ID, it.PID); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if err := a.variantUploadJob(ctx, run); err != nil { // finds the file in the trash
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`DELETE FROM core_jobs`); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := a.media.Restore(ctx, s.ID, it.PID); err != nil || !changed {
		t.Fatal(changed, err)
	}
	updated := func() { a.events.Publish(ctx, events.Event{Name: events.MediaUpdated, SiteID: s.ID, Media: it.PID}) }
	updated()
	if rs := jobRows(t, a, jobVariantUpload); len(rs) != 1 || rs[0].Dedupe != it.PID || len(jobRows(t, a, jobVariants)) != 0 {
		t.Errorf("upload rows = %+v, %d builds, want one upload", rs, len(jobRows(t, a, jobVariants)))
	}
	// Once uploaded, an edit queues nothing.
	if err := a.variantUploadJob(ctx, run); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`DELETE FROM core_jobs`); err != nil {
		t.Fatal(err)
	}
	updated()
	if n := len(jobRows(t, a, jobVariantUpload)) + len(jobRows(t, a, jobVariants)); n != 0 {
		t.Errorf("an edit of an uploaded file queued %d jobs", n)
	}
	list, err := a.jobs.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(list, func(j jobs.Info) bool { return j.Name == "core.variant_upload" && j.Heavy }) {
		t.Errorf("core.variant_upload is not heavy: %+v", list)
	}
}

// The scan (queued at the start) and the daily purge queue the uploads of what is only on disk, icons and on-demand
// sizes too; a site that is gone and a bad payload do not stop the job.
func TestScanQueuesUploads(t *testing.T) {
	ctx := context.Background()
	a, _, _ := uploadApp(t)
	s, _ := a.sites.ByHost(ctx, "one.localhost")
	it := uploadPNG(t, a, s.ID, 800, 500)
	if rec := get(a, "one.localhost", it.VariantURL("icon-32", a.sitePresets("t")["icon-32"], 32)); rec.Code != 200 {
		t.Fatalf("icon = %d", rec.Code)
	}
	queues := func(what string, f func() error) {
		t.Helper()
		if _, err := a.db.Exec(`DELETE FROM core_jobs`); err != nil {
			t.Fatal(err)
		}
		if err := f(); err != nil {
			t.Fatal(err)
		}
		if rs := jobRows(t, a, jobVariantUpload); len(rs) != 1 || rs[0].Dedupe != it.PID || rs[0].SiteID != s.ID {
			t.Errorf("%s: upload rows = %+v, want one of %s", what, rs, it.PID)
		}
	}
	queues("scan", func() error { return a.scanVariants(ctx, jobs.Job{}) })
	queues("purge", func() error { return a.purgeMedia(ctx) })

	run := jobs.Job{SiteID: s.ID, Payload: []byte(`{"pid":"` + it.PID + `"}`)}
	if err := a.variantUploadJob(ctx, run); err != nil {
		t.Fatal(err)
	}
	var name string
	if err := a.db.QueryRow(`SELECT name FROM core_media_variants`).Scan(&name); err != nil || !strings.HasSuffix(name, ".png") {
		t.Errorf("recorded %q, %v, want the icon", name, err)
	}
	run.SiteID = 999
	if err := a.variantUploadJob(ctx, run); err != nil {
		t.Errorf("site gone: %v", err)
	}
	if err := a.variantUploadJob(ctx, jobs.Job{SiteID: s.ID, Payload: []byte(`{}`)}); err == nil || errors.Is(err, context.Canceled) {
		t.Errorf("no pid: %v", err)
	}
}

func TestBuildUploadAndPurgeTakeEveryTheme(t *testing.T) {
	ctx := context.Background()
	a, _ := s3App(t, cardTheme(t, "a", cardA), cardTheme(t, "b", cardB))
	s := createSite(t, a, "ab.localhost", "a")
	it := uploadPNG(t, a, s.ID, 1000, 800)
	if err := a.SaveThemeTest(ctx, s.ID, "t1", []site.Arm{{Theme: "b", Share: 50}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := a.scanVariants(ctx, jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if rs := jobRows(t, a, jobVariants); len(rs) != 1 || rs[0].Dedupe != it.PID {
		t.Fatalf("variant rows = %+v, want one of %s", rs, it.PID)
	}
	run := jobs.Job{SiteID: s.ID, Payload: []byte(`{"pid":"` + it.PID + `"}`)}
	if err := a.variantsJob(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := a.variantUploadJob(ctx, run); err != nil {
		t.Fatal(err)
	}
	uploaded := func(preset string) bool {
		t.Helper()
		var n int
		file := path.Base(cardURL(t, it, preset))
		const count = `SELECT count(*) FROM core_media_variants WHERE name LIKE ?`
		if err := a.db.QueryRow(count, "%/"+file).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}
	want := func(what string, inA, inB bool) {
		t.Helper()
		if gotA, gotB := uploaded(cardA), uploaded(cardB); gotA != inA || gotB != inB {
			t.Errorf("%s: a's card recorded %v, b's %v, want %v and %v", what, gotA, gotB, inA, inB)
		}
	}
	want("uploaded", true, true)
	if err := a.purgeMedia(ctx); err != nil {
		t.Fatal(err)
	}
	want("purge during the test", true, true)
	if err := a.DeleteThemeTest(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.purgeMedia(ctx); err != nil {
		t.Fatal(err)
	}
	want("purge after the draft", true, false)
}
