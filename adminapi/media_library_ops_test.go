package adminapi

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"testing"
	"time"

	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/theme"
)

// newLibEnv is a collEnv with the media permissions (Author uploads, Editor manages) and media fields on pages.
func newLibEnv(t *testing.T) *collEnv {
	t.Helper()
	return newCollEnvPerms(t, collPerms, mediaFields)
}

func (c *collEnv) mpath(rest string) string { return fmt.Sprintf("/sites/%d/media%s", c.s1.ID, rest) }

// as is the cookie of the person named.
func (c *collEnv) as(name string) reqOpt { return withCookie(c.cookies[name]) }

// named stores a file with a name on site 1.
func (c *collEnv) named(name, kind string) media.Item {
	c.t.Helper()
	mime := map[string]string{media.KindImage: "image/png", media.KindSVG: "image/svg+xml", media.KindPDF: "application/pdf", media.KindVideo: "video/mp4"}[kind]
	return c.addMedia(c.s1.ID, name, kind, mime, []byte(fmt.Sprintf("%s-%d", name, fileSeq.Add(1))))
}

// exec runs a statement on the test DB.
func (c *collEnv) exec(q string, args ...any) {
	c.t.Helper()
	if _, err := c.db.ExecContext(context.Background(), q, args...); err != nil {
		c.t.Fatal(q, err)
	}
}

// useIn records in the index that entry (pages.page, doc d-<entry>) of locale uses it at path.
func (c *collEnv) useIn(it media.Item, entry, locale, path string, altEmpty bool) {
	c.t.Helper()
	c.exec(`INSERT INTO core_media_uses (site_id, media_id, owner, type, doc_id, entry_id, locale, path, in_draft, in_live, alt_empty)
		VALUES (?, ?, 'entry', 'pages.page', ?, ?, ?, ?, TRUE, FALSE, ?)`, it.SiteID, it.ID, "d-"+entry, entry, locale, path, altEmpty)
}

func (c *collEnv) listMedia(query string, who string) mediaPage {
	c.t.Helper()
	rec := c.do("GET", c.mpath(query), nil, c.as(who))
	if rec.Code != http.StatusOK {
		c.t.Fatalf("list %s = %d %s", query, rec.Code, rec.Body)
	}
	var p mediaPage
	decode(c.t, rec, &p)
	return p
}

func (c *collEnv) item(pid string) MediaItem {
	c.t.Helper()
	rec := c.do("GET", c.mpath("/"+pid), nil, c.as("editor"))
	if rec.Code != http.StatusOK {
		c.t.Fatalf("get %s = %d %s", pid, rec.Code, rec.Body)
	}
	var it MediaItem
	decode(c.t, rec, &it)
	return it
}

// patch sends a PATCH of pid with the file's current updatedAt.
func (c *collEnv) patch(pid string, body map[string]any, who string) *httptest.ResponseRecorder {
	c.t.Helper()
	if _, ok := body["updatedAt"]; !ok {
		body["updatedAt"] = c.item(pid).UpdatedAt
	}
	return c.do("PATCH", c.mpath("/"+pid), body, c.as(who))
}

func patched(t *testing.T, rec *httptest.ResponseRecorder) MediaPatched {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("patch = %d %s", rec.Code, rec.Body)
	}
	var out MediaPatched
	decode(t, rec, &out)
	return out
}

func problemOf(t *testing.T, rec *httptest.ResponseRecorder) Problem {
	t.Helper()
	var p Problem
	decode(t, rec, &p)
	return p
}

// The search looks at file names and the alt text of every language, never at captions.
func TestSearchMatchesAltAnyLanguage(t *testing.T) {
	c := newLibEnv(t)
	rack, cat, hidden := c.named("homelab.jpg", media.KindImage), c.named("cat.png", media.KindImage), c.named("x.png", media.KindImage)
	setDefaultAlt(t, c, rack, "uk", "Стійка в шафі")
	setDefaultAlt(t, c, rack, "en", "Server rack")
	c.exec(`INSERT INTO core_media_text (media_id, locale, caption) VALUES (?, 'en', 'Rack in the hall')`, cat.ID)
	setDefaultAlt(t, c, hidden, "de", "Serverschrank")
	c.exec(`UPDATE core_media SET hidden = TRUE WHERE id = ?`, hidden.ID)

	for q, want := range map[string][]string{
		"шафі":        {rack.PID},
		"server":      {rack.PID}, // ASCII case does not matter
		"Serverschr":  nil,        // hidden: the pickers never offer it
		"cat":         {cat.PID},
		"in the hall": nil, // a caption is not searched
	} {
		if got := pidsOfPage(c.listMedia("?q="+url.QueryEscape(q), "author")); !samePIDs(got, want) {
			t.Errorf("q=%q = %v, want %v", q, got, want)
		}
	}
	// The library shows hidden files.
	if got := pidsOfPage(c.listMedia("?library=true&q=Serverschr", "author")); !samePIDs(got, []string{hidden.PID}) {
		t.Errorf("library q = %v", got)
	}
}

// readZip returns the files of a zip by name.
func readZip(t *testing.T, b []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = string(body)
	}
	return out
}

// putFile sends a file as the multipart body of PUT path (below the site).
func (c *collEnv) putFile(path, name string, body []byte, opts ...reqOpt) *httptest.ResponseRecorder {
	c.t.Helper()
	form, ct := multipartBody(c.t, name, body, nil)
	return c.do("PUT", c.mpath(path), form, append(opts, withHeader("Content-Type", ct))...)
}

// Unused and Missing alt, the item's uses and missing languages, and the library's numbers.
func TestFiltersUnusedAndMissingAlt(t *testing.T) {
	c := newLibEnv(t)
	noAlt, withAlt, unused := c.named("a.png", media.KindImage), c.named("b.png", media.KindImage), c.named("c.png", media.KindImage)
	video, poster := c.named("v.mp4", media.KindVideo), c.named("p.png", media.KindImage)
	logo := c.named("logo.svg", media.KindSVG)
	trashed := c.named("t.png", media.KindImage)
	c.exec(`UPDATE core_media SET poster_id = ? WHERE id = ?`, poster.ID, video.ID)
	c.exec(`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`, trashed.ID)
	c.useIn(noAlt, "p1", "en", "/fields/cover", false)
	c.useIn(noAlt, "p2", "uk", "/fields/cover", true)
	c.useIn(withAlt, "p1", "en", "/blocks/0/data/image", false)
	// A setting has no language: its missing alt is the site's default language's.
	c.exec(`INSERT INTO core_media_uses (site_id, media_id, owner, path, in_draft, in_live, alt_empty)
		VALUES (?, ?, 'setting', '/settings/general/logo', TRUE, TRUE, TRUE)`, c.s1.ID, logo.ID)

	// A poster of a live video is a use.
	if got := pidsOfPage(c.listMedia("?unused=true", "author")); !samePIDs(got, []string{video.PID, unused.PID}) {
		t.Errorf("unused = %v", got)
	}
	if got := pidsOfPage(c.listMedia("?missingAlt=true", "author")); !samePIDs(got, []string{logo.PID, noAlt.PID}) {
		t.Errorf("missing alt = %v", got)
	}
	byPID := map[string]MediaItem{}
	for _, it := range c.listMedia("", "author").Items {
		byPID[it.PID] = it
	}
	for pid, want := range map[string]struct {
		uses    int
		missing []string
	}{
		noAlt.PID: {2, []string{"uk"}}, withAlt.PID: {1, []string{}}, unused.PID: {0, []string{}},
		poster.PID: {1, []string{}}, logo.PID: {1, []string{"en"}},
	} {
		it := byPID[pid]
		if it.Uses != want.uses || !reflect.DeepEqual(it.MissingAlt, want.missing) {
			t.Errorf("%s: uses %d missing %v, want %d %v", pid, it.Uses, it.MissingAlt, want.uses, want.missing)
		}
	}

	rec := c.do("GET", c.mpath("/stats"), nil, c.as("clerk"))
	var st MediaStats
	decode(t, rec, &st)
	var bytes int64
	for _, it := range []media.Item{noAlt, withAlt, unused, video, poster, logo} {
		bytes += it.Size
	}
	if want := (MediaStats{Files: 6, Bytes: bytes, Unused: 2, MissingAlt: 2, Trashed: 1, Driver: "local"}); rec.Code != 200 || st != want {
		t.Errorf("stats = %d %+v, want %+v", rec.Code, st, want)
	}
}

// The library's other filters and sorts, each paged by its own cursor.
func TestLibrarySortsAndFilters(t *testing.T) {
	c := newLibEnv(t)
	b := c.named("B.png", media.KindImage)
	a := c.named("a.pdf", media.KindPDF)
	cc := c.named("c.png", media.KindImage)
	c.exec(`UPDATE core_media SET size = 10, created_at = '2026-10-01T10:00:00Z', created_by = ? WHERE id = ?`, c.users["author"].ID, b.ID)
	c.exec(`UPDATE core_media SET size = 30, created_at = '2026-11-02T10:00:00Z' WHERE id = ?`, a.ID)
	c.exec(`UPDATE core_media SET size = 20, created_at = '2026-11-03T10:00:00Z' WHERE id = ?`, cc.ID)

	pages := func(query string) []string {
		t.Helper()
		var all []string
		next := ""
		for i := 0; ; i++ {
			q := query + "&limit=2"
			if next != "" {
				q += "&cursor=" + next
			}
			p := c.listMedia(q, "author")
			all = append(all, pidsOfPage(p)...)
			if next = p.Next; next == "" || i > 5 {
				return all
			}
		}
	}
	for query, want := range map[string][]string{
		"?sort=newest":                      {cc.PID, a.PID, b.PID},
		"?sort=oldest":                      {b.PID, a.PID, cc.PID},
		"?sort=name":                        {a.PID, b.PID, cc.PID},
		"?sort=size":                        {a.PID, cc.PID, b.PID},
		"?kind=image&sort=name":             {b.PID, cc.PID},
		"?from=2026-11-01&to=2026-11-02":    {a.PID},
		"?by=" + itoa(c.users["author"].ID): {b.PID},
	} {
		if got := pages(query); !samePIDs(got, want) {
			t.Errorf("%s = %v, want %v", query, got, want)
		}
	}
	wantProblem(t, c.do("GET", c.mpath("?sort=name&cursor=zz"), nil, c.as("author")), 422, "invalid_cursor")
	wantProblem(t, c.do("GET", c.mpath("?from=yesterday"), nil, c.as("author")), 422, "invalid_date")
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// A file used anywhere cannot be deleted; the answer lists where it is used.
func TestDeleteUsedRefused(t *testing.T) {
	c := newLibEnv(t)
	used, logo, poster, free := c.named("used.png", media.KindImage), c.named("logo.png", media.KindImage),
		c.named("poster.png", media.KindImage), c.named("free.png", media.KindImage)
	video := c.named("v.mp4", media.KindVideo)
	c.exec(`UPDATE core_media SET poster_id = ? WHERE id = ?`, poster.ID, video.ID)
	c.put(module.Entry{ID: "p1", DocID: "d-p1", SiteID: c.s1.ID, Locale: "en", Slug: "p1", Status: "draft",
		Fields: raw(t, map[string]any{"title": "Home lab", "cover": mediaVal(used.PID, "Rack")})})
	c.useIn(used, "p1", "en", "/fields/cover", false)
	c.exec(`INSERT INTO core_media_uses (site_id, media_id, owner, path, in_draft, in_live) VALUES (?, ?, 'setting', '/settings/general/logo', TRUE, TRUE)`, c.s1.ID, logo.ID)
	c.events.take()

	rec := c.do("DELETE", c.mpath("/"+used.PID), nil, c.as("editor"))
	wantProblem(t, rec, http.StatusConflict, "in_use")
	want := []MediaUse{{Owner: "entry", Type: "pages.page", Doc: "d-p1", Entry: "p1", Locale: "en", Title: "Home lab", Status: "draft",
		Path: "/fields/cover", Field: "Cover", Alt: "Rack", InDraft: true, Version: "v1"}}
	if got := problemOf(t, rec).Uses; !reflect.DeepEqual(got, want) {
		t.Errorf("uses = %+v\nwant %+v", got, want)
	}
	rec = c.do("DELETE", c.mpath("/"+logo.PID), nil, c.as("editor"))
	wantProblem(t, rec, http.StatusConflict, "in_use")
	if got := problemOf(t, rec).Uses; len(got) != 1 || got[0].Owner != "setting" || got[0].Path != "/settings/general/logo" || got[0].Field != "logo" {
		t.Errorf("setting use = %+v", got)
	}
	rec = c.do("DELETE", c.mpath("/"+poster.PID), nil, c.as("editor"))
	wantProblem(t, rec, http.StatusConflict, "in_use")
	if got := problemOf(t, rec).Uses; len(got) != 1 || got[0].Owner != "poster" || got[0].Doc != video.PID || got[0].Title != "v.mp4" {
		t.Errorf("poster use = %+v", got)
	}
	if got := c.events.take(); len(got) != 0 {
		t.Errorf("refused deletes announced %+v", got)
	}
	for _, it := range []media.Item{used, logo, poster} {
		if c.item(it.PID).Trashed {
			t.Errorf("%s trashed", it.Name)
		}
	}

	// An unused file goes to the trash; the admin still reads it.
	if rec := c.do("DELETE", c.mpath("/"+free.PID), nil, c.as("editor")); rec.Code != http.StatusNoContent {
		t.Fatalf("delete unused = %d %s", rec.Code, rec.Body)
	}
	if !c.item(free.PID).Trashed {
		t.Error("not trashed")
	}
	if got, want := c.events.take(), []events.Event{{Name: events.MediaDeleted, SiteID: c.s1.ID, Media: free.PID}}; !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}
	// Undo.
	rec = c.do("POST", c.mpath("/"+free.PID+"/restore"), nil, c.as("editor"))
	var back MediaItem
	decode(t, rec, &back)
	if rec.Code != 200 || back.Trashed {
		t.Errorf("restore = %d %s", rec.Code, rec.Body)
	}
	if got, want := c.events.take(), []events.Event{{Name: events.MediaUpdated, SiteID: c.s1.ID, Media: free.PID}}; !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}
	// Another site's file is not found through this one.
	other := c.addMedia(c.s2.ID, "o.png", media.KindImage, "image/png", []byte("other site"))
	wantProblem(t, c.do("DELETE", c.mpath("/"+other.PID), nil, c.as("owner")), http.StatusNotFound, "not_found")
}

// Undo after the same bytes came back meanwhile keeps both files as copies.
func TestRestoreAfterReupload(t *testing.T) {
	c := newLibEnv(t)
	body := []byte("same bytes")
	first := c.addMedia(c.s1.ID, "a.png", media.KindImage, "image/png", body)
	if rec := c.do("DELETE", c.mpath("/"+first.PID), nil, c.as("editor")); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	second := c.addMedia(c.s1.ID, "a.png", media.KindImage, "image/png", body)
	if rec := c.do("POST", c.mpath("/"+first.PID+"/restore"), nil, c.as("editor")); rec.Code != 200 {
		t.Fatalf("restore = %d %s", rec.Code, rec.Body)
	}
	if c.item(first.PID).Trashed || c.item(second.PID).Trashed {
		t.Error("both files should be live")
	}
}

// Bulk delete trashes the unused files and reports the used ones.
func TestBulkMixedDelete(t *testing.T) {
	c := newLibEnv(t)
	x, y, z := c.named("x.png", media.KindImage), c.named("y.png", media.KindImage), c.named("z.png", media.KindImage)
	c.useIn(x, "p1", "en", "/fields/cover", false)
	c.useIn(y, "p2", "en", "/fields/cover", false)
	c.events.take()
	rec := c.do("POST", c.mpath("/bulk"), map[string]any{"action": "delete", "pids": []string{x.PID, y.PID, z.PID, "000000000000"}}, c.as("editor"))
	if rec.Code != 200 {
		t.Fatalf("bulk = %d %s", rec.Code, rec.Body)
	}
	var out BulkOut
	decode(t, rec, &out)
	codes := map[string]string{}
	for _, r := range out.Results {
		codes[r.PID] = r.Code
		if r.Code == "in_use" && len(r.Uses) != 1 {
			t.Errorf("%s: uses %+v", r.PID, r.Uses)
		}
	}
	if want := map[string]string{x.PID: "in_use", y.PID: "in_use", z.PID: "", "000000000000": "not_found"}; !reflect.DeepEqual(codes, want) || out.Done != 1 || out.Refused != 3 {
		t.Errorf("results = %+v (done %d refused %d), want %v", out.Results, out.Done, out.Refused, want)
	}
	if !c.item(z.PID).Trashed || c.item(x.PID).Trashed || c.item(y.PID).Trashed {
		t.Error("only z should be in the trash")
	}
	if got, want := c.events.take(), []events.Event{{Name: events.MediaDeleted, SiteID: c.s1.ID, Media: z.PID}}; !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}
	wantProblem(t, c.do("POST", c.mpath("/bulk"), map[string]any{"action": "explode", "pids": []string{x.PID}}, c.as("editor")), 400, "validation")
}

// Tags are created on the fly, by name, once per site whatever the case; folders are flat, one per file.
func TestTagsCreatedOnTheFly(t *testing.T) {
	c := newLibEnv(t)
	x, y := c.named("x.png", media.KindImage), c.named("y.png", media.KindImage)
	c.events.take()

	out := patched(t, c.patch(x.PID, map[string]any{"tags": []string{"Travel", " homelab ", "travel"}}, "editor"))
	if !reflect.DeepEqual(out.Item.Tags, []string{"homelab", "Travel"}) {
		t.Errorf("tags = %v", out.Item.Tags)
	}
	if got, want := c.events.take(), []events.Event{{Name: events.MediaUpdated, SiteID: c.s1.ID, Media: x.PID}}; !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}
	// Another case of a known tag is that tag.
	if out := patched(t, c.patch(y.PID, map[string]any{"tags": []string{"TRAVEL"}}, "editor")); !reflect.DeepEqual(out.Item.Tags, []string{"Travel"}) {
		t.Errorf("tags of y = %v", out.Item.Tags)
	}
	tags := func() []MediaGroup {
		t.Helper()
		rec := c.do("GET", c.mpath("/tags"), nil, c.as("author"))
		var out []MediaGroup
		decode(t, rec, &out)
		for i := range out {
			out[i].ID = 0
		}
		return out
	}
	if got, want := tags(), []MediaGroup{{Name: "homelab", Files: 1}, {Name: "Travel", Files: 2}}; !reflect.DeepEqual(got, want) {
		t.Errorf("tags = %+v, want %+v", got, want)
	}
	rec := c.do("POST", c.mpath("/bulk"), map[string]any{"action": "tag", "pids": []string{x.PID, y.PID}, "value": "Trips"}, c.as("editor"))
	if rec.Code != 200 {
		t.Fatalf("bulk tag = %d %s", rec.Code, rec.Body)
	}
	rec = c.do("POST", c.mpath("/bulk"), map[string]any{"action": "untag", "pids": []string{x.PID, y.PID}, "value": "travel"}, c.as("editor"))
	if rec.Code != 200 {
		t.Fatalf("bulk untag = %d %s", rec.Code, rec.Body)
	}
	if got, want := tags(), []MediaGroup{{Name: "homelab", Files: 1}, {Name: "Travel", Files: 0}, {Name: "Trips", Files: 2}}; !reflect.DeepEqual(got, want) {
		t.Errorf("tags after bulk = %+v, want %+v", got, want)
	}
	var all []MediaGroup
	decode(t, c.do("GET", c.mpath("/tags"), nil, c.as("author")), &all)
	id := func(name string) string {
		for _, tg := range all {
			if tg.Name == name {
				return itoa(tg.ID)
			}
		}
		t.Fatalf("no tag %q", name)
		return ""
	}
	if got := pidsOfPage(c.listMedia("?tag="+id("Trips"), "author")); !samePIDs(got, []string{y.PID, x.PID}) {
		t.Errorf("tag filter = %v", got)
	}
	wantProblem(t, c.do("DELETE", c.mpath("/tags/"+id("Trips")), nil, c.as("editor")), http.StatusConflict, "not_empty")
	wantProblem(t, c.do("PATCH", c.mpath("/tags/"+id("Travel")), map[string]any{"name": "trips"}, c.as("editor")), http.StatusConflict, "exists")
	if rec := c.do("PATCH", c.mpath("/tags/"+id("Travel")), map[string]any{"name": "Holidays"}, c.as("editor")); rec.Code != 200 {
		t.Errorf("rename tag = %d %s", rec.Code, rec.Body)
	}
	if rec := c.do("DELETE", c.mpath("/tags/"+id("Travel")), nil, c.as("editor")); rec.Code != http.StatusNoContent {
		t.Errorf("delete empty tag = %d %s", rec.Code, rec.Body)
	}

	// Folders: created by name (twice is the same folder), one per file.
	rec = c.do("POST", c.mpath("/folders"), map[string]any{"name": "Photos"}, c.as("editor"))
	var photos MediaGroup
	decode(t, rec, &photos)
	if rec.Code != 200 || photos.ID == 0 || photos.Name != "Photos" {
		t.Fatalf("create folder = %d %s", rec.Code, rec.Body)
	}
	var again MediaGroup
	decode(t, c.do("POST", c.mpath("/folders"), map[string]any{"name": "photos"}, c.as("editor")), &again)
	if again.ID != photos.ID {
		t.Errorf("same name made folder %d, want %d", again.ID, photos.ID)
	}
	if out := patched(t, c.patch(x.PID, map[string]any{"folder": photos.ID}, "editor")); out.Item.Folder != photos.ID {
		t.Errorf("folder = %d", out.Item.Folder)
	}
	rec = c.do("POST", c.mpath("/bulk"), map[string]any{"action": "move", "pids": []string{y.PID}, "value": itoa(photos.ID)}, c.as("editor"))
	if rec.Code != 200 {
		t.Fatalf("bulk move = %d %s", rec.Code, rec.Body)
	}
	if got := pidsOfPage(c.listMedia("?folder="+itoa(photos.ID), "author")); !samePIDs(got, []string{y.PID, x.PID}) {
		t.Errorf("folder filter = %v", got)
	}
	var folders []MediaGroup
	decode(t, c.do("GET", c.mpath("/folders"), nil, c.as("author")), &folders)
	if len(folders) != 1 || folders[0].Files != 2 {
		t.Errorf("folders = %+v", folders)
	}
	wantProblem(t, c.do("DELETE", c.mpath("/folders/"+itoa(photos.ID)), nil, c.as("editor")), http.StatusConflict, "not_empty")
	c.do("POST", c.mpath("/bulk"), map[string]any{"action": "move", "pids": []string{x.PID, y.PID}, "value": ""}, c.as("editor"))
	if got := pidsOfPage(c.listMedia("?folder=none", "author")); !samePIDs(got, []string{y.PID, x.PID}) {
		t.Errorf("no folder = %v", got)
	}
	if rec := c.do("DELETE", c.mpath("/folders/"+itoa(photos.ID)), nil, c.as("editor")); rec.Code != http.StatusNoContent {
		t.Errorf("delete empty folder = %d %s", rec.Code, rec.Body)
	}
	// Another site's folder is not one of this site's.
	rec = c.do("POST", fmt.Sprintf("/sites/%d/media/folders", c.s2.ID), map[string]any{"name": "Theirs"}, c.as("owner"))
	var theirs MediaGroup
	decode(t, rec, &theirs)
	wantProblem(t, c.patch(x.PID, map[string]any{"folder": theirs.ID}, "editor"), http.StatusUnprocessableEntity, "no_folder")
	before := c.item(x.PID).UpdatedAt
	p := wantProblem(t, c.do("POST", c.mpath("/bulk"), map[string]any{"action": "move", "pids": []string{x.PID, y.PID}, "value": itoa(theirs.ID)},
		c.as("editor")), http.StatusUnprocessableEntity, "no_folder")
	wantLocation(t, p, "/value")
	if it := c.item(x.PID); it.Folder != 0 || it.UpdatedAt != before {
		t.Errorf("moved to another site's folder: %+v", it)
	}
	wantProblem(t, c.do("DELETE", c.mpath("/folders/"+itoa(theirs.ID)), nil, c.as("owner")), http.StatusNotFound, "not_found")
}

// PATCH changes the file's name, focal point, texts and hidden flag, with the updatedAt check.
func TestPatchFile(t *testing.T) {
	c := newLibEnv(t)
	x := c.named("x.png", media.KindImage)
	loaded := c.item(x.PID).UpdatedAt
	c.events.take()
	out := patched(t, c.do("PATCH", c.mpath("/"+x.PID), map[string]any{"updatedAt": loaded, "name": "Rack.png",
		"focal": map[string]any{"x": 0.2, "y": 0.8}, "hidden": true,
		"text": map[string]any{"en": map[string]any{"caption": "In the hall", "credit": "Me"}}}, c.as("editor")))
	it := out.Item
	if it.Name != "Rack.png" || it.Focal != (MediaFocal{0.2, 0.8}) || !it.Hidden || it.Text["en"] != (MediaText{Caption: "In the hall", Credit: "Me"}) {
		t.Errorf("item = %+v", it)
	}
	if it.UpdatedAt == loaded {
		t.Error("updatedAt did not move")
	}
	// A change loaded before is refused, even within the same second.
	wantProblem(t, c.do("PATCH", c.mpath("/"+x.PID), map[string]any{"updatedAt": loaded, "hidden": false}, c.as("editor")), http.StatusConflict, "conflict")
	if got, want := c.events.take(), []events.Event{{Name: events.MediaUpdated, SiteID: c.s1.ID, Media: x.PID}}; !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}
	// A patch that changes nothing moves nothing and announces nothing.
	same := c.item(x.PID)
	out = patched(t, c.patch(x.PID, map[string]any{"name": "Rack.png", "hidden": true, "focal": map[string]any{"x": 0.2, "y": 0.8},
		"tags": []string{}, "text": map[string]any{"en": map[string]any{"caption": "In the hall"}}}, "editor"))
	if out.Item.UpdatedAt != same.UpdatedAt {
		t.Errorf("no-op patch moved updatedAt %s → %s", same.UpdatedAt, out.Item.UpdatedAt)
	}
	if got := c.events.take(); len(got) != 0 {
		t.Errorf("no-op patch announced %+v", got)
	}
	// Only the site's languages; an empty name is refused.
	wantProblem(t, c.patch(x.PID, map[string]any{"text": map[string]any{"fr": map[string]any{"alt": "x"}}}, "editor"), 422, "invalid_locale")
	wantProblem(t, c.patch(x.PID, map[string]any{"name": "  "}, "editor"), 422, "invalid_name")
}

// The item's version is its content's: the first 8 hex of the sha256, moved by Replace and by no change of texts,
// focal point or tags; a video carries its poster's.
func TestItemVersion(t *testing.T) {
	c := newLibEnv(t)
	body := []byte("version-body")
	x := c.addMedia(c.s1.ID, "x.png", media.KindImage, "image/png", body)
	sum := sha256.Sum256(body)
	want := hex.EncodeToString(sum[:])[:8]
	if v := c.item(x.PID).Version; v != want {
		t.Fatalf("version = %q, want %q", v, want)
	}
	before := c.item(x.PID)
	out := patched(t, c.patch(x.PID, map[string]any{"focal": map[string]any{"x": 0.1, "y": 0.9}, "hidden": true,
		"tags": []string{"a"}, "text": map[string]any{"en": map[string]any{"caption": "c"}}}, "editor"))
	if out.Item.UpdatedAt == before.UpdatedAt || out.Item.Version != want || c.item(x.PID).Version != want {
		t.Errorf("a patch moved the version: %q (updatedAt %s → %s)", out.Item.Version, before.UpdatedAt, out.Item.UpdatedAt)
	}
	for _, it := range c.listMedia("", "author").Items {
		if it.PID == x.PID && it.Version != want {
			t.Errorf("list version = %q, want %q", it.Version, want)
		}
	}
	// Replace brings other bytes: another version.
	rec := c.putFile("/"+x.PID+"/file", "y.png", pngBytes(t, 4, 3, color.White), c.as("editor"))
	var replaced MediaItem
	decode(t, rec, &replaced)
	if rec.Code != 200 || replaced.Version == "" || replaced.Version == want || c.item(x.PID).Version != replaced.Version {
		t.Errorf("replace = %d version %q (was %q)", rec.Code, replaced.Version, want)
	}
	// A video's poster has its own.
	video, poster := c.named("v.mp4", media.KindVideo), c.named("p.png", media.KindImage)
	c.exec(`UPDATE core_media SET poster_id = ? WHERE id = ?`, poster.ID, video.ID)
	if v := c.item(video.PID); v.Poster != poster.PID || v.PosterVersion != poster.Version() || v.Version != video.Version() || v.PosterVersion == v.Version {
		t.Errorf("video = %+v, poster version want %q", v, poster.Version())
	}
}

// Every change of the library needs media.manage; any role on the site reads it.
func TestManageNeedsPermission(t *testing.T) {
	c := newLibEnv(t)
	x := c.named("x.png", media.KindImage)
	upd := c.item(x.PID).UpdatedAt
	png := pngBytes(t, 4, 3, color.White)
	for _, who := range []string{"author", "clerk"} {
		for _, r := range []struct {
			method, path string
			body         any
		}{
			{"PATCH", "/" + x.PID, map[string]any{"updatedAt": upd, "hidden": true}},
			{"DELETE", "/" + x.PID, nil},
			{"POST", "/" + x.PID + "/restore", nil},
			{"POST", "/bulk", map[string]any{"action": "hide", "pids": []string{x.PID}}},
			{"POST", "/folders", map[string]any{"name": "F"}},
			{"PATCH", "/folders/1", map[string]any{"name": "G"}},
			{"DELETE", "/folders/1", nil},
			{"PATCH", "/tags/1", map[string]any{"name": "G"}},
			{"DELETE", "/tags/1", nil},
		} {
			wantProblem(t, c.do(r.method, c.mpath(r.path), r.body, c.as(who)), http.StatusForbidden, "forbidden")
		}
		wantProblem(t, c.putFile("/"+x.PID+"/file", "y.png", png, c.as(who)), http.StatusForbidden, "forbidden")
		for _, path := range []string{"", "/stats", "/folders", "/tags", "/" + x.PID, "/" + x.PID + "/uses", "/download?pids=" + x.PID} {
			if rec := c.do("GET", c.mpath(path), nil, c.as(who)); rec.Code != http.StatusOK {
				t.Errorf("%s GET %s = %d %s", who, path, rec.Code, rec.Body)
			}
		}
	}
	for _, path := range []string{"", "/stats", "/" + x.PID + "/uses"} {
		wantProblem(t, c.do("GET", c.mpath(path), nil, c.as("nobody")), http.StatusForbidden, "forbidden")
	}
	if rec := c.patch(x.PID, map[string]any{"hidden": true}, "editor"); rec.Code != 200 {
		t.Errorf("editor patch = %d %s", rec.Code, rec.Body)
	}
}

// The zip of the files asked for, under their display names.
func TestDownloadZip(t *testing.T) {
	c := newLibEnv(t)
	x := c.addMedia(c.s1.ID, "Фото.png", media.KindImage, "image/png", []byte("first"))
	y := c.addMedia(c.s1.ID, "Фото.png", media.KindImage, "image/png", []byte("second"))
	rec := c.do("GET", c.mpath("/download?pids="+x.PID+","+y.PID), nil, c.as("author"))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("download = %d %v", rec.Code, rec.Header())
	}
	files := readZip(t, rec.Body.Bytes())
	if want := map[string]string{"Фото.png": "first", "Фото (2).png": "second"}; !reflect.DeepEqual(files, want) {
		t.Errorf("zip = %v, want %v", files, want)
	}
	other := c.addMedia(c.s2.ID, "o.png", media.KindImage, "image/png", []byte("other"))
	wantProblem(t, c.do("GET", c.mpath("/download?pids="+x.PID+","+other.PID), nil, c.as("author")), http.StatusNotFound, "not_found")
}

// The drawer's crop previews are the site theme's fill presets (social first, the built-in icons and fit presets
// left out, at most three), with the site's public origin and its languages.
func TestMediaPresets(t *testing.T) {
	presets := map[string]theme.Preset{
		"social":      {Op: "fill", W: 1200, H: 630},
		"admin-thumb": {Op: "fit", W: 480},
		"icon-32":     {Op: "fill", W: 32, H: 32},
		"square":      {Op: "fill", W: 600, H: 600},
		"card":        {Op: "fill", W: 800, H: 500},
		"thumb":       {Op: "fit", W: 600},
		"wide":        {Op: "fill", W: 1600, H: 600},
	}
	var asked string
	e := newEnvWith(t, "admin.example", mediaPerms, func(d *Deps) {
		d.Presets = func(themeID string) map[string]theme.Preset {
			asked = themeID
			return presets
		}
	})
	s := e.site("one.example")
	if err := e.sites.AddLocale(context.Background(), s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	if err := e.sites.AddHost(context.Background(), s.ID, "www.one.example"); err != nil {
		t.Fatal(err)
	}
	e.user("owner@site.test", true)
	owner := e.signIn("owner@site.test", goodPw)
	rec := e.do("GET", fmt.Sprintf("/sites/%d/media/presets", s.ID), nil, withCookie(owner))
	if rec.Code != http.StatusOK {
		t.Fatalf("presets = %d %s", rec.Code, rec.Body)
	}
	var got MediaPresets
	decode(t, rec, &got)
	want := MediaPresets{Origin: "https://one.example", Locales: []string{"en", "uk"},
		Fill: []MediaCrop{{Name: "social", Width: 1200, Height: 630}, {Name: "card", Width: 800, Height: 500}, {Name: "square", Width: 600, Height: 600}}}
	if !reflect.DeepEqual(got, want) || asked != "default" {
		t.Errorf("presets = %+v (theme %q)\nwant %+v", got, asked, want)
	}
	wantProblem(t, e.do("GET", fmt.Sprintf("/sites/%d/media/presets", s.ID), nil), http.StatusUnauthorized, "unauthenticated")
	// A member of another site learns nothing of this one.
	other := e.site("two.example")
	e.grant(e.user("other@site.test", false), other, "admin")
	oc := e.signIn("other@site.test", goodPw)
	wantProblem(t, e.do("GET", fmt.Sprintf("/sites/%d/media/presets", s.ID), nil, withCookie(oc)), http.StatusForbidden, "forbidden")
}

// With the bucket unreachable every change of bytes answers 503 storage_unavailable and changes nothing.
func TestStorageDown(t *testing.T) {
	c := newLibEnv(t)
	c.media.SetRemote("")
	live := c.upload(c.s1.ID, "/media", "live.png", pngBytes(t, 4, 4, color.White), nil, c.as("editor"))
	var it MediaItem
	decode(t, live, &it)
	x, trashed := c.named("x.png", media.KindImage), c.named("y.png", media.KindImage)
	if _, _, err := c.media.Trash(context.Background(), c.s1.ID, trashed.PID); err != nil {
		t.Fatal(err)
	}
	video := c.named("v.mp4", media.KindVideo)
	c.events.take()
	files := countMedia(t, c.env)
	var opens int
	c.mem.Fail = func(op, _ string) error {
		if op == "open" {
			opens++
		}
		return errors.New("connection refused")
	}

	down := func(what string, rec *httptest.ResponseRecorder) {
		t.Helper()
		body := rec.Body.String()
		wantProblem(t, rec, http.StatusServiceUnavailable, "storage_unavailable")
		var p Problem
		if err := json.Unmarshal([]byte(body), &p); err != nil || p.Detail != "The media storage does not answer. Nothing was changed; try again." {
			t.Errorf("%s: detail %q", what, p.Detail)
		}
	}
	body := pngBytes(t, 8, 8, color.Black)
	down("upload", c.upload(c.s1.ID, "/media", "new.png", body, nil, c.as("editor")))
	down("poster", c.upload(c.s1.ID, "/media/"+video.PID+"/poster", "poster.png", body, nil, c.as("editor")))
	form, ct := multipartBody(t, "b.png", body, nil)
	down("replace", c.do("PUT", c.mpath("/"+it.PID+"/file"), form, c.as("editor"), withHeader("Content-Type", ct)))
	down("delete", c.do("DELETE", c.mpath("/"+x.PID), nil, c.as("editor")))
	down("restore", c.do("POST", c.mpath("/"+trashed.PID+"/restore"), nil, c.as("editor")))

	// The bucket is asked once, not for every file: each call to a bucket that is down takes its time.
	opens = 0
	rec := c.do("POST", c.mpath("/bulk"), map[string]any{"action": "delete", "pids": []string{x.PID, it.PID}}, c.as("editor"))
	var out BulkOut
	decode(t, rec, &out)
	if want := []BulkResult{{PID: x.PID, Code: "storage_unavailable"}, {PID: it.PID, Code: "storage_unavailable"}}; !reflect.DeepEqual(out.Results, want) || out.Refused != 2 || opens != 1 {
		t.Errorf("bulk = %+v after %d reads, want %+v after 1", out, opens, want)
	}

	c.mem.Fail = nil
	if n := countMedia(t, c.env); n != files {
		t.Errorf("%d files, want %d", n, files)
	}
	if now := c.item(it.PID); now.Version != it.Version || now.Trashed {
		t.Errorf("replaced file = %+v", now)
	}
	if c.item(x.PID).Trashed || !c.item(trashed.PID).Trashed {
		t.Error("delete or restore changed the file")
	}
	if got := c.events.take(); len(got) != 0 {
		t.Errorf("events = %+v", got)
	}
	if rec := c.do("DELETE", c.mpath("/"+x.PID), nil, c.as("editor")); rec.Code != http.StatusNoContent {
		t.Errorf("delete once it answers = %d %s", rec.Code, rec.Body)
	}
}

// The old object goes only after the pages were told of the replacement: the request queues its delete and publishes,
// a background run deletes.
func TestReplacePublishesBeforeDelete(t *testing.T) {
	c := newLibEnv(t)
	c.media.SetRemote("")
	rec := c.upload(c.s1.ID, "/media", "a.png", pngBytes(t, 4, 4, color.White), nil, c.as("editor"))
	var it MediaItem
	decode(t, rec, &it)
	c.events.take()
	var deletes []string
	c.mem.Fail = func(op, key string) error {
		if op == "delete" {
			deletes = append(deletes, key)
		}
		return nil
	}
	if rec := c.putFile("/"+it.PID+"/file", "b.png", pngBytes(t, 8, 8, color.Black), c.as("editor")); rec.Code != http.StatusOK {
		t.Fatalf("replace = %d %s", rec.Code, rec.Body)
	}
	if got, want := c.events.take(), []events.Event{{Name: events.MediaReplaced, SiteID: c.s1.ID, Media: it.PID}}; !reflect.DeepEqual(got, want) || len(deletes) != 0 {
		t.Errorf("events %+v after the deletes %q, want %+v after none", got, deletes, want)
	}
	if left, err := c.media.DrainDeletes(context.Background()); err != nil || left != 0 || len(deletes) != 1 {
		t.Errorf("drain: %d left, %v, deletes %q", left, err, deletes)
	}
}

// One file with bad bytes is not a storage that is down: the files after it are still deleted.
func TestBulkDeleteBadObject(t *testing.T) {
	c := newLibEnv(t)
	c.media.SetRemote("")
	x, y := c.named("x.png", media.KindImage), c.named("y.png", media.KindImage)
	c.exec(`UPDATE core_media SET size = size + 1 WHERE id = ?`, x.ID)
	rec := c.do("POST", c.mpath("/bulk"), map[string]any{"action": "delete", "pids": []string{x.PID, y.PID}}, c.as("editor"))
	var out BulkOut
	decode(t, rec, &out)
	if want := []BulkResult{{PID: x.PID, Code: "failed"}, {PID: y.PID, OK: true}}; !reflect.DeepEqual(out.Results, want) {
		t.Errorf("bulk = %+v, want %+v", out.Results, want)
	}
}

// The trash screen: the list is for media.manage and says when a file goes for good; bulk restore and purge act on it.
func TestTrashListRestorePurge(t *testing.T) {
	c := newLibEnv(t)
	a, b, live := c.named("a.png", media.KindImage), c.named("b.png", media.KindImage), c.named("live.png", media.KindImage)
	for _, it := range []media.Item{a, b} {
		if rec := c.do("DELETE", c.mpath("/"+it.PID), nil, c.as("editor")); rec.Code != http.StatusNoContent {
			t.Fatalf("delete = %d %s", rec.Code, rec.Body)
		}
	}
	c.events.take()

	wantProblem(t, c.do("GET", c.mpath("/trash"), nil, c.as("author")), http.StatusForbidden, "forbidden")
	var page MediaPage
	decode(t, c.do("GET", c.mpath("/trash"), nil, c.as("editor")), &page)
	if len(page.Items) != 2 || page.Next != "" {
		t.Fatalf("trash = %+v", page)
	}
	for _, it := range page.Items {
		at, err := time.Parse(timeLayout, it.TrashedAt)
		if err != nil || !it.Trashed || it.PurgeAt != at.AddDate(0, 0, media.TrashDays).Format(timeLayout) {
			t.Errorf("%s: trashedAt %q purgeAt %q (%v)", it.PID, it.TrashedAt, it.PurgeAt, err)
		}
	}
	if it := c.item(live.PID); it.TrashedAt != "" || it.PurgeAt != "" {
		t.Errorf("a live file has trash dates: %+v", it)
	}
	var st MediaStats
	decode(t, c.do("GET", c.mpath("/stats"), nil, c.as("author")), &st)
	if st.Trashed != 2 || st.Files != 1 {
		t.Errorf("stats = %+v", st)
	}

	bulk := func(action string, pids ...string) (map[string]string, BulkOut) {
		t.Helper()
		rec := c.do("POST", c.mpath("/bulk"), map[string]any{"action": action, "pids": pids}, c.as("editor"))
		if rec.Code != 200 {
			t.Fatalf("bulk %s = %d %s", action, rec.Code, rec.Body)
		}
		var out BulkOut
		decode(t, rec, &out)
		codes := map[string]string{}
		for _, r := range out.Results {
			codes[r.PID] = r.Code
		}
		return codes, out
	}

	// Restore.
	if codes, out := bulk("restore", a.PID, "000000000000"); out.Done != 1 || codes[a.PID] != "" || codes["000000000000"] != "not_found" {
		t.Errorf("restore = %v %+v", codes, out)
	}
	if c.item(a.PID).Trashed {
		t.Error("not restored")
	}
	if got, want := c.events.take(), []events.Event{{Name: events.MediaUpdated, SiteID: c.s1.ID, Media: a.PID}}; !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}

	// Purge takes only files of the trash.
	codes, out := bulk("purge", b.PID, live.PID)
	if out.Done != 1 || codes[b.PID] != "" || codes[live.PID] != "not_trashed" {
		t.Errorf("purge = %v %+v", codes, out)
	}
	wantProblem(t, c.do("GET", c.mpath("/"+b.PID), nil, c.as("editor")), http.StatusNotFound, "not_found")
	if got := c.events.take(); len(got) != 0 {
		t.Errorf("purge announced %+v", got)
	}
	wantProblem(t, c.do("POST", c.mpath("/bulk"), map[string]any{"action": "purge", "pids": []string{a.PID}}, c.as("author")), http.StatusForbidden, "forbidden")

	// Another site's trash is not here.
	other := c.addMedia(c.s2.ID, "o.png", media.KindImage, "image/png", []byte("other site trash"))
	c.exec(`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`, other.ID)
	if codes, _ := bulk("purge", other.PID); codes[other.PID] != "not_found" {
		t.Errorf("another site's file: %v", codes)
	}
}
