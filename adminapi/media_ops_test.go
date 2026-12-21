package adminapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"testing"

	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/module"
)

func (e *env) addMedia(siteID int64, name, kind, mime string, body []byte) media.Item {
	e.t.Helper()
	sum := sha256.Sum256(body)
	it := media.Item{SiteID: siteID, Kind: kind, MIME: mime, Name: name, Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}
	if err := e.media.Create(context.Background(), &it, bytes.NewReader(body)); err != nil {
		e.t.Fatal(err)
	}
	return it
}

func TestAdminRawNeedsMember(t *testing.T) {
	e := newEnv(t, "admin.example")
	a, b := e.site("a.example"), e.site("b.example")
	member := e.user("member@example.com", false)
	other := e.user("other@example.com", false)
	e.grant(member, a, "author")
	e.grant(other, b, "admin")
	it := e.addMedia(a.ID, `Знімок "екрана".png`, media.KindImage, "image/png", []byte("0123456789abcdef"))
	svg := e.addMedia(a.ID, "x.svg", media.KindSVG, "image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
	raw := func(siteID int64, pid, what string) string {
		return "/sites/" + strconv.FormatInt(siteID, 10) + "/media/" + pid + "/" + what
	}

	// Not signed in → 401; no role on the site → 403.
	wantProblem(t, e.do("GET", raw(a.ID, it.PID, "raw"), nil), http.StatusUnauthorized, "unauthenticated")
	oc := e.signIn("other@example.com", goodPw)
	for _, what := range []string{"raw", "thumb"} {
		wantProblem(t, e.do("GET", raw(a.ID, it.PID, what), nil, withCookie(oc)), http.StatusForbidden, "forbidden")
		// A file of site A is never served through site B's path.
		wantProblem(t, e.do("GET", raw(b.ID, it.PID, what), nil, withCookie(oc)), http.StatusNotFound, "not_found")
	}

	mc := e.signIn("member@example.com", goodPw)
	rec := e.do("GET", raw(a.ID, it.PID, "raw"), nil, withCookie(mc))
	if rec.Code != http.StatusOK || rec.Body.String() != "0123456789abcdef" {
		t.Fatalf("raw = %d %q", rec.Code, rec.Body.String())
	}
	for k, v := range map[string]string{
		"Content-Type":           "image/png",
		"Content-Disposition":    "inline; filename*=UTF-8''%D0%97%D0%BD%D1%96%D0%BC%D0%BE%D0%BA%20%22%D0%B5%D0%BA%D1%80%D0%B0%D0%BD%D0%B0%22.png",
		"ETag":                   `"` + it.SHA256 + `"`,
		"Cache-Control":          "private, no-cache", // revalidated, not refetched
		"X-Content-Type-Options": "nosniff",
	} {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("raw %s = %q, want %q", k, got, v)
		}
	}
	rec = e.do("GET", raw(a.ID, it.PID, "raw"), nil, withCookie(mc), withHeader("Range", "bytes=2-4"))
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "234" {
		t.Errorf("raw range = %d %q", rec.Code, rec.Body.String())
	}
	if rec := e.do("GET", raw(a.ID, it.PID, "raw"), nil, withCookie(mc), withHeader("If-None-Match", `"`+it.SHA256+`"`)); rec.Code != http.StatusNotModified {
		t.Errorf("raw revalidation = %d, want 304", rec.Code)
	}
	// A file of unknown size has no variant: its thumb is the file.
	rec = e.do("GET", raw(a.ID, it.PID, "thumb"), nil, withCookie(mc))
	if rec.Code != http.StatusOK || rec.Body.String() != "0123456789abcdef" || rec.Header().Get("Content-Disposition") != "" ||
		rec.Header().Get("Cache-Control") != "private, no-cache" {
		t.Errorf("thumb = %d %q disposition %q cache %q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Disposition"), rec.Header().Get("Cache-Control"))
	}
	if rec := e.do("GET", raw(a.ID, svg.PID, "raw"), nil, withCookie(mc)); rec.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Errorf("svg raw CSP = %q, want sandbox", rec.Header().Get("Content-Security-Policy"))
	}

	// The admin still reads a trashed file.
	if _, err := e.db.ExecContext(context.Background(), `UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	if rec := e.do("GET", raw(a.ID, it.PID, "raw"), nil, withCookie(mc)); rec.Code != http.StatusOK {
		t.Errorf("trashed raw = %d, want 200", rec.Code)
	}
	for _, pid := range []string{"zzzzzzzzzzzz", "..%2F..%2Fx", "000000000000"} {
		wantProblem(t, e.do("GET", raw(a.ID, pid, "raw"), nil, withCookie(mc)), http.StatusNotFound, "not_found")
	}
}

// mediaPerms are the core's media permissions as the app registers them.
var mediaPerms = append([]module.Permission{
	{ID: media.PermUpload, Label: "Upload media", Group: "Media", Defaults: []string{"editor", "author"}},
	{ID: media.PermManage, Label: "Manage media files", Group: "Media", Defaults: []string{"editor"}},
}, testPerms...)

// multipartBody is a form with the file under "file" and the extra fields.
func multipartBody(t *testing.T, name string, body []byte, fields map[string]string) (string, string) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for k, v := range fields {
		w.WriteField(k, v)
	}
	fw, err := w.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(body)
	w.Close()
	return b.String(), w.FormDataContentType()
}

func (e *env) upload(siteID int64, path, name string, body []byte, fields map[string]string, opts ...reqOpt) *httptest.ResponseRecorder {
	e.t.Helper()
	form, ct := multipartBody(e.t, name, body, fields)
	return e.do("POST", "/sites/"+strconv.FormatInt(siteID, 10)+path, form, append(opts, withHeader("Content-Type", ct))...)
}

func pngBytes(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(m, m.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestUploadNeedsPermission(t *testing.T) {
	e := newEnvWith(t, "admin.example", mediaPerms, nil)
	a := e.site("a.example")
	viewer := e.user("viewer@example.com", false)
	author := e.user("author@example.com", false)
	e.setRole(viewer, a, e.roleWith("Viewer"))
	e.grant(author, a, "author")
	body := pngBytes(t, 4, 4, color.White)

	wantProblem(t, e.upload(a.ID, "/media", "a.png", body, nil), http.StatusUnauthorized, "unauthenticated")
	vc := e.signIn("viewer@example.com", goodPw)
	wantProblem(t, e.upload(a.ID, "/media", "a.png", body, nil, withCookie(vc)), http.StatusForbidden, "forbidden")
	ac := e.signIn("author@example.com", goodPw)
	if rec := e.upload(a.ID, "/media", "a.png", body, nil, withCookie(ac)); rec.Code != http.StatusCreated {
		t.Fatalf("author upload = %d %s", rec.Code, rec.Body)
	}
	// No CSRF header, no upload.
	wantProblem(t, e.upload(a.ID, "/media", "b.png", body, nil, withCookie(ac), noOpenholm), http.StatusForbidden, "csrf")
}

func TestUploadAPI(t *testing.T) {
	var log eventLog
	e := newEnvWith(t, "admin.example", mediaPerms, func(d *Deps) { d.Events = log.bus() })
	a := e.site("a.example")
	e.user("owner@example.com", true)
	c := withCookie(e.signIn("owner@example.com", goodPw))
	body := pngBytes(t, 6, 4, color.NRGBA{0x10, 0x20, 0x30, 0xff})

	rec := e.upload(a.ID, "/media", "Знімок екрана.png", body, nil, c)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	var it MediaItem
	decode(t, rec, &it)
	if !media.ValidPID(it.PID) || it.Kind != "image" || it.MIME != "image/png" || it.Name != "Знімок екрана.png" ||
		it.URL != "/_media/"+it.PID+"/%D0%97%D0%BD%D1%96%D0%BC%D0%BE%D0%BA-%D0%B5%D0%BA%D1%80%D0%B0%D0%BD%D0%B0.png" ||
		it.Width != 6 || it.Height != 4 || it.Color != "#102030" || it.Size != int64(len(body)) || it.Focal != (MediaFocal{0.5, 0.5}) ||
		it.Uses != 0 || it.Hidden || it.Trashed || len(it.Text) != 0 || it.CreatedAt == "" {
		t.Errorf("item = %+v", it)
	}
	want := []events.Event{{Name: events.MediaUploaded, SiteID: a.ID, Media: it.PID}}
	if got := log.take(); !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}

	// The same bytes again: 409 naming the file there, with its alt text; nothing announced.
	if _, err := e.db.Exec(`INSERT INTO core_media_text (media_id, locale, alt) SELECT id, 'en', 'A dark box' FROM core_media WHERE pid = ?`, it.PID); err != nil {
		t.Fatal(err)
	}
	rec = e.upload(a.ID, "/media", "again.png", body, nil, c)
	var dup struct {
		Code     string    `json:"code"`
		Existing MediaItem `json:"existing"`
	}
	decode(t, rec, &dup)
	if rec.Code != http.StatusConflict || dup.Code != "duplicate" || dup.Existing.PID != it.PID || dup.Existing.Text["en"].Alt != "A dark box" {
		t.Errorf("duplicate = %d %s", rec.Code, rec.Body)
	}
	if got := log.take(); len(got) != 0 {
		t.Errorf("duplicate announced %+v", got)
	}
	// "Upload copy".
	rec = e.upload(a.ID, "/media", "again.png", body, map[string]string{"copy": "1"}, c)
	var cp MediaItem
	decode(t, rec, &cp)
	if rec.Code != http.StatusCreated || cp.PID == it.PID || cp.Name != "again.png" {
		t.Errorf("copy = %d %s", rec.Code, rec.Body)
	}

	wantProblem(t, e.upload(a.ID, "/media", "x.docx", []byte("PK\x03\x04[Content_Types].xml"), nil, c), http.StatusUnprocessableEntity, "unsupported")
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:], 6000)
	binary.BigEndian.PutUint32(ihdr[4:], 5000)
	ihdr[8], ihdr[9] = 8, 6
	bomb := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"), ihdr[:]...)
	bomb = binary.BigEndian.AppendUint32(bomb, crc32.ChecksumIEEE(append([]byte("IHDR"), ihdr[:]...)))
	wantProblem(t, e.upload(a.ID, "/media", "big.png", bomb, nil, c), http.StatusUnprocessableEntity, "too_many_pixels")
	wantProblem(t, e.upload(a.ID, "/media", "huge.png", make([]byte, media.MaxSize+1), nil, c), http.StatusRequestEntityTooLarge, "too_large")
	if got := log.take(); len(got) != 1 {
		t.Errorf("events after the refusals = %+v, want the copy's only", got)
	}
}

func TestPosterUpload(t *testing.T) {
	var log eventLog
	e := newEnvWith(t, "admin.example", mediaPerms, func(d *Deps) { d.Events = log.bus() })
	a := e.site("a.example")
	e.user("owner@example.com", true)
	c := withCookie(e.signIn("owner@example.com", goodPw))
	video := e.addMedia(a.ID, "clip.mp4", media.KindVideo, "video/mp4", []byte("\x00\x00\x00\x14ftypisom\x00\x00\x02\x00isom"))
	img := e.addMedia(a.ID, "a.png", media.KindImage, "image/png", pngBytes(t, 2, 2, color.White))
	frame := pngBytes(t, 16, 9, color.Black)

	rec := e.upload(a.ID, "/media/"+video.PID+"/poster", "poster.png", frame, nil, c)
	var it MediaItem
	decode(t, rec, &it)
	if rec.Code != http.StatusOK || it.PID != video.PID || !media.ValidPID(it.Poster) {
		t.Fatalf("poster = %d %s", rec.Code, rec.Body)
	}
	poster, err := e.media.Get(context.Background(), a.ID, it.Poster)
	if err != nil || poster.Kind != media.KindImage || poster.Width != 16 {
		t.Errorf("poster file %+v %v", poster, err)
	}
	want := []events.Event{{Name: events.MediaUploaded, SiteID: a.ID, Media: it.Poster}, {Name: events.MediaUpdated, SiteID: a.ID, Media: video.PID}}
	if got := log.take(); !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}
	// The same frame again links the file already there.
	rec = e.upload(a.ID, "/media/"+video.PID+"/poster", "poster.png", frame, nil, c)
	var again MediaItem
	decode(t, rec, &again)
	if rec.Code != http.StatusOK || again.Poster != it.Poster {
		t.Errorf("same poster = %d %s", rec.Code, rec.Body)
	}

	wantProblem(t, e.upload(a.ID, "/media/"+img.PID+"/poster", "p.png", frame, nil, c), http.StatusUnprocessableEntity, "not_video")
	wantProblem(t, e.upload(a.ID, "/media/"+video.PID+"/poster", "p.pdf", []byte("%PDF-1.4\n%%EOF"), nil, c), http.StatusUnprocessableEntity, "unsupported")
	wantProblem(t, e.upload(a.ID, "/media/000000000000/poster", "p.png", frame, nil, c), http.StatusNotFound, "not_found")
}

// Neither an upload nor a refused form leaves a temp file behind.
func TestUploadLeavesNoTempFiles(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	e := newEnvWith(t, "admin.example", mediaPerms, nil)
	a := e.site("a.example")
	e.user("owner@example.com", true)
	c := withCookie(e.signIn("owner@example.com", goodPw))
	big := pngBytes(t, 300, 300, color.NRGBA{1, 2, 3, 255}) // over the 8 KB the parser keeps in memory
	if len(big) < 8<<10 {
		big = append(big, make([]byte, 8<<10)...) // trailing bytes are cut on upload
	}
	if rec := e.upload(a.ID, "/media", "a.png", big, nil, c); rec.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	// Two files under "file": refused before the operation runs.
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for _, n := range []string{"a.png", "b.png"} {
		fw, _ := w.CreateFormFile("file", n)
		fw.Write(big)
	}
	w.Close()
	rec := e.do("POST", "/sites/"+strconv.FormatInt(a.ID, 10)+"/media", b.String(), c, withHeader("Content-Type", w.FormDataContentType()))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("two files = %d %s", rec.Code, rec.Body)
	}
	if ents, _ := os.ReadDir(tmp); len(ents) != 0 {
		t.Errorf("temp files left: %v", ents)
	}
}

// A poster changes live output: media.manage, or media.upload for the person who uploaded the video.
func TestPosterNeedsManageOrOwnVideo(t *testing.T) {
	e := newEnvWith(t, "admin.example", mediaPerms, nil)
	a := e.site("a.example")
	mine := e.user("mine@example.com", false)
	other := e.user("other@example.com", false)
	editor := e.user("editor@example.com", false)
	e.grant(mine, a, "author")
	e.grant(other, a, "author")
	e.grant(editor, a, "editor")
	videoOf := func(by int64, tag string) media.Item {
		body := []byte("\x00\x00\x00\x14ftypisom\x00\x00\x02\x00isom" + tag)
		sum := sha256.Sum256(body)
		it := media.Item{SiteID: a.ID, Kind: media.KindVideo, MIME: "video/mp4", Name: "v.mp4", Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:]), CreatedBy: by}
		if err := e.media.Create(context.Background(), &it, bytes.NewReader(body)); err != nil {
			t.Fatal(err)
		}
		return it
	}
	v := videoOf(mine.ID, "1")
	frame := pngBytes(t, 4, 4, color.Black)
	path := "/media/" + v.PID + "/poster"

	wantProblem(t, e.upload(a.ID, path, "p.png", frame, nil, withCookie(e.signIn("other@example.com", goodPw))), http.StatusForbidden, "forbidden")
	if n := countMedia(t, e); n != 1 {
		t.Errorf("a refused poster was stored: %d files", n)
	}
	if rec := e.upload(a.ID, path, "p.png", frame, nil, withCookie(e.signIn("mine@example.com", goodPw))); rec.Code != http.StatusOK {
		t.Errorf("own video = %d %s", rec.Code, rec.Body)
	}
	if rec := e.upload(a.ID, path, "q.png", pngBytes(t, 5, 5, color.Black), nil, withCookie(e.signIn("editor@example.com", goodPw))); rec.Code != http.StatusOK {
		t.Errorf("editor = %d %s", rec.Code, rec.Body)
	}
}

func countMedia(t *testing.T, e *env) int {
	t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM core_media`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A turned WebP over the re-encode cap has its own answer: "25 megapixels" would be wrong for it.
func TestUploadErrTurnTooLarge(t *testing.T) {
	p, ok := Deps{}.uploadErr(context.Background(), media.ErrTurnTooLarge).(*Problem)
	if !ok || p.Status != http.StatusUnprocessableEntity || p.Code != "turn_too_large" {
		t.Fatalf("uploadErr = %+v, want 422 turn_too_large", p)
	}
}
