package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"testing"

	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/module"
)

func (c *collEnv) uses(pid, who string) []MediaUse {
	c.t.Helper()
	rec := c.do("GET", c.mpath("/"+pid+"/uses"), nil, c.as(who))
	if rec.Code != http.StatusOK {
		c.t.Fatalf("uses = %d %s", rec.Code, rec.Body)
	}
	var out []MediaUse
	decode(c.t, rec, &out)
	return out
}

func (c *collEnv) blocksOf(id string) string {
	c.t.Helper()
	e, err := c.fc.Get(context.Background(), c.s1.ID, id)
	if err != nil {
		c.t.Fatal(err)
	}
	return string(e.Blocks)
}

// Where used: each use with its page's title and status, the field and the alt it has.
func TestUsesList(t *testing.T) {
	c := newLibEnv(t)
	img := c.named("rack.png", media.KindImage)
	c.put(module.Entry{ID: "p1", DocID: "d-p1", SiteID: c.s1.ID, Locale: "en", Slug: "p1", Status: "published",
		Fields: raw(t, map[string]any{"title": "Home lab"}), Blocks: raw(t, []any{imageBlock(img.PID, "A rack")})})
	c.useIn(img, "p1", "en", "/blocks/0/data/image", false)
	c.exec(`UPDATE core_media_uses SET in_live = TRUE`)
	want := []MediaUse{{Owner: "entry", Type: "pages.page", Doc: "d-p1", Entry: "p1", Locale: "en", Title: "Home lab", Status: "published",
		Path: "/blocks/0/data/image", Field: "Image", Alt: "A rack", InDraft: true, InLive: true, Version: "v1"}}
	if got := c.uses(img.PID, "author"); !reflect.DeepEqual(got, want) {
		t.Errorf("uses = %+v\nwant %+v", got, want)
	}
	// A member who may not view pages learns only that a page uses the file.
	restricted := []MediaUse{{Owner: "entry", Type: "pages.page", Locale: "en", InDraft: true, InLive: true, Restricted: true}}
	if got := c.uses(img.PID, "clerk"); !reflect.DeepEqual(got, restricted) {
		t.Errorf("clerk uses = %+v\nwant %+v", got, restricted)
	}
	wantProblem(t, c.do("GET", c.mpath("/000000000000/uses"), nil, c.as("clerk")), http.StatusNotFound, "not_found")
}

// A use in a page that went to the trash is told as such, with the page's title for who may open the trash (the type's
// Delete permission); a person who may only view the type learns it is in the trash and no more.
func TestUsesOfTrashedEntry(t *testing.T) {
	c := newLibEnv(t)
	img := c.named("rack.png", media.KindImage)
	c.put(module.Entry{ID: "p1", DocID: "d-p1", SiteID: c.s1.ID, Locale: "en", Slug: "p1", Status: "draft",
		Fields: raw(t, map[string]any{"title": "Home lab"}), Blocks: raw(t, []any{imageBlock(img.PID, "A rack")})})
	c.useIn(img, "p1", "en", "/blocks/0/data/image", false)
	c.trashDelete("editor", "/p1?version=v1")
	want := []MediaUse{{Owner: "entry", Type: "pages.page", Doc: "d-p1", Entry: "p1", Locale: "en", Title: "Home lab", Trashed: true,
		Path: "/blocks/0/data/image", InDraft: true}}
	if got := c.uses(img.PID, "editor"); !reflect.DeepEqual(got, want) {
		t.Errorf("editor uses = %+v\nwant %+v", got, want)
	}
	want[0].Title = ""
	if got := c.uses(img.PID, "author"); !reflect.DeepEqual(got, want) {
		t.Errorf("author uses = %+v\nwant %+v", got, want)
	}
}

// Review Focus #5: an alt set from the library with the version the library loaded never overwrites an autosave
// that came in between: 409 changed, the draft as the editor left it.
func TestUseAltConflict(t *testing.T) {
	c := newLibEnv(t)
	img := c.named("rack.png", media.KindImage)
	by := c.users["editor"].ID
	c.put(module.Entry{ID: "p1", DocID: "d-p1", SiteID: c.s1.ID, Locale: "en", Slug: "p1", Status: "draft", CreatedBy: &by,
		Fields: raw(t, map[string]any{"title": "P"}), Blocks: raw(t, []any{imageBlock(img.PID, "")})})
	c.useIn(img, "p1", "en", "/blocks/0/data/image", true)
	loaded := c.uses(img.PID, "editor")[0].Version

	// The editor autosaves the page meanwhile.
	if rec := c.do("PUT", c.path("/p1"), map[string]any{"slug": "p1", "version": loaded, "fields": map[string]any{"title": "P2"},
		"blocks": []any{imageBlock(img.PID, "")}}, c.as("editor")); rec.Code != 200 {
		t.Fatalf("autosave = %d %s", rec.Code, rec.Body)
	}
	draft := c.blocksOf("p1")
	c.events.take()
	body := map[string]any{"type": "pages.page", "entry": "p1", "path": "/blocks/0/data/image", "alt": "A rack", "version": loaded}
	wantProblem(t, c.do("PUT", c.mpath("/"+img.PID+"/uses/alt"), body, c.as("editor")), http.StatusConflict, "changed")
	if got := c.blocksOf("p1"); got != draft {
		t.Errorf("draft changed by a stale alt: %s", got)
	}
	if got := c.events.take(); len(got) != 0 {
		t.Errorf("a refused alt announced %+v", got)
	}

	// With the version it has now, the alt lands in the draft and is announced like any draft write.
	body["version"] = c.uses(img.PID, "editor")[0].Version
	rec := c.do("PUT", c.mpath("/"+img.PID+"/uses/alt"), body, c.as("editor"))
	var use MediaUse
	decode(t, rec, &use)
	if rec.Code != 200 || use.Alt != "A rack" || use.Version == body["version"] {
		t.Fatalf("alt = %d %s", rec.Code, rec.Body)
	}
	e, _ := c.fc.Get(context.Background(), c.s1.ID, "p1")
	if want := `[{"data":{"image":{"alt":"A rack","id":"` + img.PID + `"}},"id":"b1","type":"image"}]`; string(e.Blocks) != want || string(e.Fields) != `{"title":"P2"}` {
		t.Errorf("draft = %s %s", e.Fields, e.Blocks)
	}
	want := []events.Event{{Name: events.ContentSaved, SiteID: c.s1.ID, Type: "pages.page", Doc: "d-p1", Entry: "p1", Locale: "en", Version: "v3"}}
	if got := c.events.take(); !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}

	// Only a use of this file, in a draft the caller may edit.
	body["version"] = use.Version
	body["path"] = "/fields/title"
	wantProblem(t, c.do("PUT", c.mpath("/"+img.PID+"/uses/alt"), body, c.as("editor")), http.StatusNotFound, "not_used")
	body["path"] = "/blocks/0/data/image"
	body["type"] = "posts.post"
	wantProblem(t, c.do("PUT", c.mpath("/"+img.PID+"/uses/alt"), body, c.as("editor")), http.StatusNotFound, "not_used")
	body["type"] = "pages.page"
	wantProblem(t, c.do("PUT", c.mpath("/"+img.PID+"/uses/alt"), body, c.as("author")), http.StatusForbidden, "forbidden")
	wantProblem(t, c.do("PUT", c.mpath("/"+img.PID+"/uses/alt"), body, c.as("clerk")), http.StatusForbidden, "forbidden")
}

// An author (pages.edit.own, media.upload) sets the alt of a use in a draft of their own.
func TestUseAltOwnDraft(t *testing.T) {
	c := newLibEnv(t)
	img := c.named("rack.png", media.KindImage)
	by := c.users["author"].ID
	c.put(module.Entry{ID: "mine", DocID: "d-mine", SiteID: c.s1.ID, Locale: "en", Slug: "mine", Status: "draft", CreatedBy: &by,
		Fields: raw(t, map[string]any{"title": "Mine", "cover": mediaVal(img.PID, "")})})
	c.useIn(img, "mine", "en", "/fields/cover", true)
	rec := c.do("PUT", c.mpath("/"+img.PID+"/uses/alt"), map[string]any{"type": "pages.page", "entry": "mine", "path": "/fields/cover",
		"alt": "Rack", "version": "v1"}, c.as("author"))
	var use MediaUse
	decode(t, rec, &use)
	if rec.Code != 200 || use.Alt != "Rack" || use.Field != "Cover" {
		t.Fatalf("own alt = %d %s", rec.Code, rec.Body)
	}
}

// A new default alt fills the uses that have none yet, in that language, in their drafts; a page changed meanwhile
// is listed, not overwritten.
func TestDefaultAltFillsEmptyUses(t *testing.T) {
	c := newLibEnv(t)
	img := c.named("cat.png", media.KindImage)
	for id, alt := range map[string]string{"empty": "", "has": "Mine", "busy": ""} {
		c.put(module.Entry{ID: id, DocID: "d-" + id, SiteID: c.s1.ID, Locale: "en", Slug: id, Status: "published",
			Fields: raw(t, map[string]any{"title": "T " + id, "cover": mediaVal(img.PID, alt)})})
		c.useIn(img, id, "en", "/fields/cover", alt == "")
	}
	c.put(module.Entry{ID: "uk", DocID: "d-uk", SiteID: c.s1.ID, Locale: "uk", Slug: "uk", Status: "draft",
		Fields: raw(t, map[string]any{"title": "T uk", "cover": mediaVal(img.PID, "")})})
	c.useIn(img, "uk", "uk", "/fields/cover", true)
	// A page that cannot be read (a failing store) is listed as failed, not skipped.
	c.put(module.Entry{ID: "broken", DocID: "d-broken", SiteID: c.s1.ID, Locale: "en", Slug: "broken", Status: "draft",
		Fields: raw(t, map[string]any{"title": "T broken", "cover": mediaVal(img.PID, "")})})
	c.useIn(img, "broken", "en", "/fields/cover", true)
	c.fc.updateErrFor = map[string]error{"busy": module.ConflictError{}}
	c.fc.getErrFor = map[string]error{"broken": errors.New("disk on fire")}
	live, _ := c.fc.Get(context.Background(), c.s1.ID, "empty")
	c.events.take()
	quietLog(t)

	out := patched(t, c.patch(img.PID, map[string]any{"text": map[string]any{"en": map[string]any{"alt": "A cat"}}}, "editor"))
	if out.Item.Text["en"].Alt != "A cat" {
		t.Errorf("default alt = %+v", out.Item.Text)
	}
	if want := []UnfilledUse{{Type: "pages.page", Entry: "broken", Reason: "failed"},
		{Type: "pages.page", Entry: "busy", Locale: "en", Title: "T busy", Reason: "changed"}}; !reflect.DeepEqual(out.Unfilled, want) {
		t.Errorf("unfilled = %+v, want %+v", out.Unfilled, want)
	}
	cover := func(id string) string {
		e, _ := c.fc.Get(context.Background(), c.s1.ID, id)
		var f struct{ Cover map[string]string }
		if err := json.Unmarshal(e.Fields, &f); err != nil {
			t.Fatal(err)
		}
		return f.Cover["alt"]
	}
	for id, want := range map[string]string{"empty": "A cat", "has": "Mine", "busy": "", "uk": ""} {
		if got := cover(id); got != want {
			t.Errorf("%s alt = %q, want %q", id, got, want)
		}
	}
	// Into the draft only: the live copy goes live at the next publish.
	if e, _ := c.fc.Get(context.Background(), c.s1.ID, "empty"); string(e.Live.Fields) != string(live.Live.Fields) {
		t.Errorf("live copy changed: %s", e.Live.Fields)
	}
	want := []events.Event{
		{Name: events.MediaUpdated, SiteID: c.s1.ID, Media: img.PID},
		{Name: events.ContentSaved, SiteID: c.s1.ID, Type: "pages.page", Doc: "d-empty", Entry: "empty", Locale: "en", Version: "v2"},
	}
	if got := c.events.take(); !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}
	// The same alt again fills nothing more.
	if out := patched(t, c.patch(img.PID, map[string]any{"text": map[string]any{"en": map[string]any{"alt": "A cat"}}}, "editor")); len(out.Unfilled) != 0 {
		t.Errorf("unchanged alt unfilled %+v", out.Unfilled)
	}
}

// A stale index (blocks reordered by a save whose index update has not landed, or failed) names a path that now
// holds another file: the default alt of this file never lands in that other file's empty alt (final review I1).
func TestDefaultAltSkipsStalePath(t *testing.T) {
	c := newLibEnv(t)
	img := c.named("cat.png", media.KindImage)
	other := c.named("dog.png", media.KindImage)
	c.put(module.Entry{ID: "p1", DocID: "d-p1", SiteID: c.s1.ID, Locale: "en", Slug: "p1", Status: "draft",
		Fields: raw(t, map[string]any{"title": "P"}), Blocks: raw(t, []any{imageBlock(other.PID, ""), imageBlock(img.PID, "")})})
	c.useIn(img, "p1", "en", "/blocks/0/data/image", true) // the index still has the order before the save
	draft := c.blocksOf("p1")
	c.events.take()

	out := patched(t, c.patch(img.PID, map[string]any{"text": map[string]any{"en": map[string]any{"alt": "A cat"}}}, "editor"))
	if len(out.Unfilled) != 0 {
		t.Errorf("unfilled = %+v", out.Unfilled)
	}
	if got := c.blocksOf("p1"); got != draft {
		t.Errorf("the alt landed at a path that holds another file: %s", got)
	}
	want := []events.Event{{Name: events.MediaUpdated, SiteID: c.s1.ID, Media: img.PID}}
	if got := c.events.take(); !reflect.DeepEqual(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}
}

// quietLog drops the logs of a test that makes failures on purpose.
func quietLog(t *testing.T) {
	t.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
}

// An alt saved into the draft of a live page shows it as Changed (Published → Changed).
func TestUseAltMarksLivePageChanged(t *testing.T) {
	c := newLibEnv(t)
	img := c.named("rack.png", media.KindImage)
	c.put(module.Entry{ID: "p1", DocID: "d-p1", SiteID: c.s1.ID, Locale: "en", Slug: "p1", Status: "published",
		Fields: raw(t, map[string]any{"title": "Home lab", "cover": mediaVal(img.PID, "")})})
	c.useIn(img, "p1", "en", "/fields/cover", true)
	before := c.uses(img.PID, "editor")[0]
	if before.Status != "published" || before.Changed {
		t.Fatalf("before = %+v", before)
	}
	rec := c.do("PUT", c.mpath("/"+img.PID+"/uses/alt"), map[string]any{"type": "pages.page", "entry": "p1", "path": "/fields/cover",
		"alt": "Rack", "version": before.Version}, c.as("editor"))
	var use MediaUse
	decode(t, rec, &use)
	if rec.Code != 200 || use.Status != "published" || !use.Changed {
		t.Fatalf("alt = %d %s", rec.Code, rec.Body)
	}
}
