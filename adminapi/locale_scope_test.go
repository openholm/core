package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"openholm.com/core/media"
	"openholm.com/core/module"
)

// newScopeEnv is a schedule env with media fields on pages; the editor is limited to "en" on site one. The entries of
// document d1 are d1-en and d1-uk.
func newScopeEnv(t *testing.T, locales ...string) *schedEnv {
	t.Helper()
	s := newSchedEnv(t, collPerms, mediaFields)
	if locales != nil {
		scopeEditor(t, s, locales)
	}
	return s
}

func scopeEditor(t *testing.T, s *schedEnv, locales []string) {
	t.Helper()
	if err := s.auth.SetSiteLocales(context.Background(), s.users["editor"].ID, s.s1.ID, locales); err != nil {
		t.Fatal(err)
	}
}

// seedDoc resets the fake with document d1 in en and uk, both in status.
func (s *schedEnv) seedDoc(status string) {
	s.seed()
	s.putDoc("d1", "d1", map[string]string{"en": status, "uk": status})
}

// scopeReq is one write call aimed at the entry id of document d1 (the call's language is the id's suffix).
type scopeReq struct {
	method, path string
	body         any
}

func TestLocaleScopeEveryWritePath(t *testing.T) {
	s := newScopeEnv(t, "en")
	sent, _ := at(2)
	sentLater, _ := at(3)
	loc := func(id string) string { return strings.TrimPrefix(id, "d1-") }
	body := func(m map[string]any) map[string]any { return m }
	for _, tc := range []struct {
		name, status string
		call         func(id string) scopeReq
		// both: the call touches the whole document, so the en entry is refused too.
		both bool
	}{
		{"create", "draft", func(id string) scopeReq {
			return scopeReq{"POST", s.path("?locale=" + loc(id)), map[string]any{"slug": "fresh", "fields": map[string]any{"title": "F"}, "blocks": []any{}}}
		}, false},
		{"update", "draft", func(id string) scopeReq { return scopeReq{"PUT", s.path("/" + id), putBody(id, "v1")} }, false},
		{"update a live entry", "published", func(id string) scopeReq { return scopeReq{"PUT", s.path("/" + id), putBody(id, "v1")} }, false},
		{"publish", "draft", func(id string) scopeReq {
			return scopeReq{"POST", s.path("/" + id + "/publish"), body(map[string]any{"version": "v1"})}
		}, false},
		{"unpublish", "published", func(id string) scopeReq {
			return scopeReq{"POST", s.path("/" + id + "/unpublish"), body(map[string]any{"version": "v1"})}
		}, false},
		{"translate", "published", func(id string) scopeReq {
			return scopeReq{"POST", s.path("/d1-en/translations"), body(map[string]any{"locale": loc(id), "mode": "copy"})}
		}, false},
		{"up to date", "draft", func(id string) scopeReq {
			return scopeReq{"POST", s.path("/" + id + "/up-to-date"), body(map[string]any{"version": "v1", "sourceVersion": 5})}
		}, false},
		{"delete", "draft", func(id string) scopeReq { return scopeReq{"DELETE", s.path("/" + id + "?version=v1"), nil} }, false},
		{"delete the document", "draft", func(id string) scopeReq {
			return scopeReq{"DELETE", s.path("/" + id + "?version=v1&all=true"), nil}
		}, true},
		{"discard", "published", func(id string) scopeReq {
			return scopeReq{"POST", s.path("/" + id + "/discard"), body(map[string]any{"version": "v1"})}
		}, false},
		{"restore a version", "published", func(id string) scopeReq {
			return scopeReq{"POST", s.path("/" + id + "/restore"), body(map[string]any{"revision": 2, "version": "v1"})}
		}, false},
		{"schedule", "draft", func(id string) scopeReq {
			return scopeReq{"PUT", s.path("/" + id + "/schedule"), body(map[string]any{"publishAt": sent})}
		}, false},
		{"schedule every language", "draft", func(id string) scopeReq {
			return scopeReq{"PUT", s.path("/" + id + "/schedule"), body(map[string]any{"publishAt": sentLater, "languages": "all"})}
		}, true},
		{"unschedule", "draft", func(id string) scopeReq {
			return scopeReq{"DELETE", s.path("/" + id + "/schedule?action=publish"), nil}
		}, false},
		{"share link", "draft", func(id string) scopeReq {
			return scopeReq{"POST", s.path("/" + id + "/preview"), body(map[string]any{"kind": "share", "ttl": "24h"})}
		}, false},
	} {
		for _, id := range []string{"d1-uk", "d1-en"} {
			s.seedDoc(tc.status)
			r := tc.call(id)
			rec := s.do(r.method, r.path, r.body, s.as("editor"))
			if id == "d1-uk" || tc.both {
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"locale_scope"`) {
					t.Errorf("%s on %s = %d %s, want 403 locale_scope", tc.name, id, rec.Code, rec.Body)
				}
				if !strings.Contains(rec.Body.String(), "You can only change en on this site.") {
					t.Errorf("%s on %s: message = %s", tc.name, id, rec.Body)
				}
				continue
			}
			if rec.Code >= 300 {
				t.Errorf("%s on %s = %d %s, want it to pass the scope check and succeed", tc.name, id, rec.Code, rec.Body)
			}
		}
	}
	// Reads stay open to a limited member.
	s.seedDoc("published")
	for _, rest := range []string{"", "/d1-uk", "/d1-uk/history", "/d1-uk/revisions/2", "/d1-uk/previews"} {
		if rec := s.do("GET", s.path(rest), nil, s.as("editor")); rec.Code != 200 {
			t.Errorf("GET %s = %d %s", rest, rec.Code, rec.Body)
		}
	}
}

// The language limit refuses a draft's alt text in another language, from the library as well.
func TestLocaleScopeMediaUses(t *testing.T) {
	s := newScopeEnv(t, "en")
	img := s.named("rack.png", media.KindImage)
	for _, loc := range []string{"en", "uk"} {
		id := "p-" + loc
		s.put(module.Entry{ID: id, DocID: "d-" + id, SiteID: s.s1.ID, Locale: loc, Slug: id, Status: "draft",
			Fields: raw(t, map[string]any{"title": "P"}), Blocks: raw(t, []any{imageBlock(img.PID, "")})})
		s.useIn(img, id, loc, "/blocks/0/data/image", true)
	}
	put := func(id string) *httptest.ResponseRecorder {
		version := s.uses(img.PID, "editor")
		var v string
		for _, u := range version {
			if u.Entry == id {
				v = u.Version
			}
		}
		return s.do("PUT", s.mpath("/"+img.PID+"/uses/alt"), map[string]any{"type": "pages.page", "entry": id,
			"path": "/blocks/0/data/image", "alt": "A rack", "version": v}, s.as("editor"))
	}
	wantProblem(t, put("p-uk"), http.StatusForbidden, "locale_scope")
	if rec := put("p-en"); rec.Code != 200 {
		t.Errorf("alt of the en page = %d %s", rec.Code, rec.Body)
	}
}

func TestLocaleScopeBulk(t *testing.T) {
	s := newScopeEnv(t, "en")
	for _, action := range []string{"publish", "unpublish", "schedule", "trash"} {
		s.seedDoc("published")
		s.put(module.Entry{ID: "solo-en", DocID: "solo", SiteID: s.s1.ID, Locale: "en", Slug: "solo", Status: "published",
			Languages: []module.LangState{{Locale: "en", ID: "solo-en", Status: "published"}}})
		s.put(module.Entry{ID: "solo-uk", DocID: "solo-uk", SiteID: s.s1.ID, Locale: "uk", Slug: "solo-uk", Status: "published",
			Languages: []module.LangState{{Locale: "uk", ID: "solo-uk", Status: "published"}}})
		sent, _ := at(2)
		body := map[string]any{"action": action, "items": items("solo-uk", "v1", "solo-en", "v1")}
		switch action {
		case "schedule":
			body["unpublishAt"] = sent
		case "publish":
			// A published entry with changes, so there is something to do.
			for _, id := range []string{"solo-uk", "solo-en"} {
				e := s.fc.entries[id]
				e.Changed = true
				s.fc.put(e)
			}
		}
		_, by := s.bulkOK("editor", body)
		wantItem(t, by, "solo-uk", "failed", reasonLocale)
		if it := by["solo-en"]; it.Outcome != "done" {
			t.Errorf("%s: solo-en = %s %q, want done", action, it.Outcome, it.Reason)
		}
		if _, ok := s.fc.entries["solo-uk"]; !ok && action == "trash" {
			t.Errorf("trash: the uk document was trashed")
		}
	}

	// The trash of a document moves every language: one outside the limit refuses it whole.
	s.seedDoc("draft")
	_, by := s.bulkOK("editor", map[string]any{"action": "trash", "items": items("d1-en", "v1")})
	wantItem(t, by, "d1-en", "failed", reasonLocale)
	wantItem(t, by, "d1-uk", "failed", reasonLocale)
	if len(s.fc.entries) == 0 || s.fc.entries["d1-en"].ID == "" {
		t.Errorf("a refused trash moved entries")
	}

	// A check says the same as a run.
	s.seedDoc("published")
	e := s.fc.entries["d1-uk"]
	e.Changed = true
	s.fc.put(e)
	_, by = s.bulkOK("editor", map[string]any{"action": "publish", "check": true, "items": items("d1-uk", "v1")})
	wantItem(t, by, "d1-uk", "failed", reasonLocale)
}

func TestLocaleScopeTrash(t *testing.T) {
	s := newScopeEnv(t, "en")
	s.seed()
	for _, loc := range []string{"en", "uk"} {
		id := "t-" + loc
		s.put(module.Entry{ID: id, DocID: "d-" + id, SiteID: s.s1.ID, Locale: loc, Slug: id, Status: "draft"})
		s.trashDelete("owner", "/"+id+"?version=v1")
	}
	s.putDoc("two", "two", map[string]string{"en": "draft", "uk": "draft"})
	rec := s.do("DELETE", s.path("/two-en?version=v1&all=true"), nil, s.as("owner"))
	if rec.Code != 200 {
		t.Fatalf("owner deletes the document = %d %s", rec.Code, rec.Body)
	}
	two := "trash-two-en"
	if _, ok := s.fc.trash[two]; !ok {
		for k := range s.fc.trash {
			if strings.HasPrefix(k, "trash-two") {
				two = k
			}
		}
	}

	for _, action := range []string{"restore", "purge"} {
		got := s.trashCall("editor", action, row("pages.page", "trash-t-uk"), row("pages.page", two), row("pages.page", "trash-t-en"))
		want := map[string]trashResultOut{
			"trash-t-uk": {TrashID: "trash-t-uk", Code: "locale_scope"},
			two:          {TrashID: two, Code: "locale_scope"},
			"trash-t-en": {TrashID: "trash-t-en", OK: true},
		}
		for _, r := range got {
			if w := want[r.TrashID]; r.Code != w.Code || r.OK != w.OK {
				t.Errorf("%s %s = %+v, want %+v", action, r.TrashID, r, w)
			}
		}
		if _, ok := s.fc.trash["trash-t-uk"]; !ok {
			t.Errorf("%s: the uk row left the trash", action)
		}
		// Put the en row back for the next action.
		if action == "restore" {
			s.trashDelete("owner", "/t-en?version="+s.fc.entries["t-en"].Version)
		}
	}

	// Empty skips what the person may not change and erases the rest.
	rec = s.do("POST", s.tpath("/empty"), nil, s.as("editor"))
	if rec.Code != 200 {
		t.Fatalf("empty = %d %s", rec.Code, rec.Body)
	}
	if _, ok := s.fc.trash["trash-t-uk"]; !ok {
		t.Errorf("empty erased the uk row")
	}
	if _, ok := s.fc.trash[two]; !ok {
		t.Errorf("empty erased a row with a uk entry")
	}
}

func TestLocaleScopeOwnerAndUnscoped(t *testing.T) {
	s := newScopeEnv(t)
	for _, tc := range []struct {
		name   string
		who    string
		scoped func()
	}{
		{"owner", "owner", nil},
		{"an editor with no limit", "editor", func() { scopeEditor(t, s, []string{}) }},
		{"an editor never limited", "editor", nil},
	} {
		if tc.scoped != nil {
			tc.scoped()
		}
		for _, r := range []scopeReq{
			{"PUT", s.path("/d1-uk"), putBody("d1", "v1")},
			{"POST", s.path("?locale=uk"), map[string]any{"slug": "fresh", "fields": map[string]any{"title": "F"}, "blocks": []any{}}},
			{"POST", s.path("/d1-en/translations"), map[string]any{"locale": "uk", "mode": "copy"}},
			{"DELETE", s.path("/d1-uk?version=v1&all=true"), nil},
		} {
			s.seedDoc("draft")
			if rec := s.do(r.method, r.path, r.body, s.as(tc.who)); rec.Code >= 300 {
				t.Errorf("%s: %s %s = %d %s", tc.name, r.method, r.path, rec.Code, rec.Body)
			}
		}
	}
	// An owner is never limited, whatever a membership row says.
	if err := s.auth.SetSiteLocales(context.Background(), s.users["owner"].ID, s.s1.ID, []string{"en"}); err == nil {
		s.seedDoc("draft")
		if rec := s.do("PUT", s.path("/d1-uk"), putBody("d1", "v1"), s.as("owner")); rec.Code != 200 {
			t.Errorf("owner with a row = %d %s", rec.Code, rec.Body)
		}
	}
}

// An agent's token acts as its user, so the MCP tools (which serve the same operations in process, with the caller's
// Authorization header) carry the same limit.
func TestLocaleScopeViaMCP(t *testing.T) {
	s := newScopeEnv(t, "en")
	s.seedDoc("draft")
	bearer := s.bearerOf(s.users["editor"], false)
	wantProblem(t, s.do("PUT", s.path("/d1-uk"), putBody("d1", "v1"), bearer), http.StatusForbidden, "locale_scope")
	wantProblem(t, s.do("POST", s.path("?locale=uk"), map[string]any{"slug": "fresh", "fields": map[string]any{"title": "F"}, "blocks": []any{}}, bearer),
		http.StatusForbidden, "locale_scope")
	if rec := s.do("PUT", s.path("/d1-en"), putBody("d1", "v1"), bearer); rec.Code != 200 {
		t.Errorf("token update of the en entry = %d %s", rec.Code, rec.Body)
	}
}

// A limit that cannot be read is a 500: never "every language".
func TestLocaleScopeUnreadableFailsClosed(t *testing.T) {
	quietLog(t)
	s := newScopeEnv(t, "en")
	s.exec(`UPDATE core_user_site_roles SET locales = 'not json' WHERE user_id = ?`, s.users["editor"].ID)
	s.seedDoc("draft")
	wantProblem(t, s.do("PUT", s.path("/d1-uk"), putBody("d1", "v1"), s.as("editor")), http.StatusInternalServerError, "internal")
	wantProblem(t, s.do("PUT", s.path("/d1-en"), putBody("d1", "v1"), s.as("editor")), http.StatusInternalServerError, "internal")
}
