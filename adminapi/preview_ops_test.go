package adminapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"openholm.com/core/module"
)

type previewLink struct{ URL, ExpiresAt string }

// rawToken cuts the token out of a preview link of site one.
func rawToken(t *testing.T, url string) string {
	t.Helper()
	raw, ok := strings.CutPrefix(url, "http://one.localhost/_preview/")
	if !ok || raw == "" {
		t.Fatalf("url = %q", url)
	}
	return raw
}

func TestShareTTLs(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	for _, tc := range []struct {
		kind, ttl string
		want      time.Duration // 0: refused with status
		status    int
	}{
		{"panel", "1h", time.Hour, 0}, {"panel", "24h", 0, 422},
		{"share", "24h", 24 * time.Hour, 0}, {"share", "72h", 72 * time.Hour, 0}, {"share", "168h", 168 * time.Hour, 0},
		{"share", "1h", 0, 422},
		// Values outside the schema's enums.
		{"share", "2h", 0, 400}, {"share", "", 0, 400}, {"forever", "1h", 0, 400},
	} {
		start := time.Now().UTC().Truncate(time.Second)
		rec := c.do("POST", c.path("/pub-own/preview"), map[string]any{"kind": tc.kind, "ttl": tc.ttl}, ed)
		if tc.want == 0 {
			if rec.Code != tc.status {
				t.Errorf("%s %q = %d %s, want %d", tc.kind, tc.ttl, rec.Code, rec.Body, tc.status)
			}
			if tc.status == 422 {
				wantLocation(t, wantProblem(t, rec, 422, "invalid_ttl"), "/ttl")
			}
			continue
		}
		if rec.Code != http.StatusCreated {
			t.Errorf("%s %q = %d %s, want 201", tc.kind, tc.ttl, rec.Code, rec.Body)
			continue
		}
		var got previewLink
		decode(t, rec, &got)
		tok, err := c.previews.Resolve(context.Background(), rawToken(t, got.URL), time.Now())
		if err != nil {
			t.Fatalf("%s %q: token does not resolve: %v", tc.kind, tc.ttl, err)
		}
		exp, err := time.Parse(timeLayout, got.ExpiresAt)
		if err != nil || !exp.Equal(tok.ExpiresAt) {
			t.Errorf("expiresAt = %q, token expires %v", got.ExpiresAt, tok.ExpiresAt)
		}
		if d := exp.Sub(start); d < tc.want || d > tc.want+2*time.Second {
			t.Errorf("%s %q lives %v", tc.kind, tc.ttl, d)
		}
		if tok.Kind != tc.kind || tok.SiteID != c.s1.ID || tok.Type != "pages.page" || tok.EntryID != "pub-own" ||
			tok.CreatedBy == nil || *tok.CreatedBy != c.users["editor"].ID {
			t.Errorf("token = %+v", tok)
		}
	}
}

func TestPreviewLinksListAndRevoke(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	var share previewLink
	decode(t, c.do("POST", c.path("/draft-own/preview"), map[string]any{"kind": "share", "ttl": "72h"}, ed), &share)
	var panel previewLink
	decode(t, c.do("POST", c.path("/draft-own/preview"), map[string]any{"kind": "panel", "ttl": "1h"}, ed), &panel)
	c.do("POST", c.path("/pub-own/preview"), map[string]any{"kind": "share", "ttl": "24h"}, ed) // another entry

	var rows []struct{ ID, CreatedAt, ExpiresAt, CreatedByName string }
	rec := c.do("GET", c.path("/draft-own/previews"), nil, ed)
	decode(t, rec, &rows)
	if len(rows) != 1 || rows[0].ExpiresAt != share.ExpiresAt || rows[0].CreatedByName != "Name of editor@site.test" || rows[0].ID == "" {
		t.Fatalf("share links = %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), rawToken(t, share.URL)) {
		t.Errorf("the list leaks the token: %s", rec.Body)
	}

	// A panel token is not revocable here: it is not a share link of the entry.
	ptok, err := c.previews.Resolve(context.Background(), rawToken(t, panel.URL), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, c.do("DELETE", c.path("/draft-own/previews/"+ptok.ID), nil, ed), 404, "not_found")
	// Nor is a share link through another entry.
	wantProblem(t, c.do("DELETE", c.path("/pub-own/previews/"+rows[0].ID), nil, ed), 404, "not_found")

	if rec := c.do("DELETE", c.path("/draft-own/previews/"+rows[0].ID), nil, ed); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	if _, err := c.previews.Resolve(context.Background(), rawToken(t, share.URL), time.Now()); err == nil {
		t.Error("revoked link still resolves")
	}
	decode(t, c.do("GET", c.path("/draft-own/previews"), nil, ed), &rows)
	if len(rows) != 0 {
		t.Errorf("after revoke = %+v", rows)
	}
}

func TestPreviewAccess(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	body := map[string]any{"kind": "share", "ttl": "24h"}
	for who, want := range map[string]int{"owner": 201, "editor": 201, "author": 201, "clerk": 403, "nobody": 403, "other": 403} {
		if rec := c.do("POST", c.path("/pub-own/preview"), body, withCookie(c.cookies[who])); rec.Code != want {
			t.Errorf("%s: preview = %d, want %d (%s)", who, rec.Code, want, rec.Body)
		}
		if rec := c.do("GET", c.path("/pub-own/previews"), nil, withCookie(c.cookies[who])); rec.Code != map[bool]int{true: 200, false: 403}[want == 201] {
			t.Errorf("%s: list = %d", who, rec.Code)
		}
	}
	if rec := c.do("POST", c.path("/pub-own/preview"), body); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous = %d", rec.Code)
	}
	ed := withCookie(c.cookies["editor"])
	wantProblem(t, c.do("POST", c.path("/missing/preview"), body, ed), 404, "not_found")
	wantProblem(t, c.do("POST", strings.Replace(c.path("/pub-own/preview"), "pages.page", "nope.type", 1), body, ed), 404, "not_found")
	// An entry of another site, through a site the caller belongs to.
	c.put(module.Entry{ID: "foreign", SiteID: c.s2.ID, Locale: "en", Slug: "foreign", Status: "draft", Fields: json.RawMessage(`{"title":"F"}`)})
	wantProblem(t, c.do("POST", c.path("/foreign/preview"), body, ed), 404, "not_found")
	wantProblem(t, c.do("POST", c.path("/pub-own/preview"), body, ed, noOpenholm), 403, "csrf")
}

// A share link hands the draft to anyone, so making or revoking one needs the right to edit
// the entry; the panel preview and the list need only the right to see it.
func TestShareLinksNeedEditRight(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	// The author may only view pub-other (the editor's page): pages.edit.own covers own pages alone.
	au, ed := withCookie(c.cookies["author"]), withCookie(c.cookies["editor"])
	share := map[string]any{"kind": "share", "ttl": "24h"}
	panel := map[string]any{"kind": "panel", "ttl": "1h"}

	wantProblem(t, c.do("POST", c.path("/pub-other/preview"), share, au), 403, "forbidden")
	if rec := c.do("POST", c.path("/pub-other/preview"), panel, au); rec.Code != http.StatusCreated {
		t.Errorf("view-only panel = %d %s", rec.Code, rec.Body)
	}

	if rec := c.do("POST", c.path("/pub-other/preview"), share, ed); rec.Code != http.StatusCreated {
		t.Fatalf("editor share = %d %s", rec.Code, rec.Body)
	}
	var rows []struct{ ID string }
	decode(t, c.do("GET", c.path("/pub-other/previews"), nil, au), &rows)
	if len(rows) != 1 {
		t.Fatalf("view-only list = %+v", rows)
	}
	wantProblem(t, c.do("DELETE", c.path("/pub-other/previews/"+rows[0].ID), nil, au), 403, "forbidden")
	if rec := c.do("DELETE", c.path("/pub-other/previews/"+rows[0].ID), nil, ed); rec.Code != http.StatusNoContent {
		t.Errorf("editor revoke = %d %s", rec.Code, rec.Body)
	}
	// On their own page the author may share.
	if rec := c.do("POST", c.path("/pub-own/preview"), share, au); rec.Code != http.StatusCreated {
		t.Errorf("author share own = %d %s", rec.Code, rec.Body)
	}
}

func TestPreviewShowContact(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	ed := withCookie(c.cookies["editor"])
	var hidden, shown previewLink
	decode(t, c.do("POST", c.path("/draft-own/preview"), map[string]any{"kind": "share", "ttl": "72h", "showContact": false}, ed), &hidden)
	decode(t, c.do("POST", c.path("/draft-own/preview"), map[string]any{"kind": "share", "ttl": "24h"}, ed), &shown)

	var rows []struct {
		ExpiresAt   string
		ShowContact *bool
	}
	rec := c.do("GET", c.path("/draft-own/previews"), nil, ed)
	decode(t, rec, &rows)
	if len(rows) != 2 {
		t.Fatalf("share links = %s", rec.Body)
	}
	for _, r := range rows {
		if r.ShowContact == nil {
			t.Fatalf("showContact missing: %s", rec.Body)
		}
		want := r.ExpiresAt == shown.ExpiresAt // the link made without the field shows the contact
		if *r.ShowContact != want {
			t.Errorf("link expiring %s: showContact = %v, want %v", r.ExpiresAt, *r.ShowContact, want)
		}
	}
}

func TestPreviewListURL(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	c.previews.SetKey(bytes.Repeat([]byte{7}, 32))
	ed := withCookie(c.cookies["editor"])
	var share previewLink
	decode(t, c.do("POST", c.path("/draft-own/preview"), map[string]any{"kind": "share", "ttl": "24h"}, ed), &share)
	var rows []struct{ URL string }
	rec := c.do("GET", c.path("/draft-own/previews"), nil, ed)
	decode(t, rec, &rows)
	if len(rows) != 1 || rows[0].URL == "" || rows[0].URL != share.URL {
		t.Fatalf("share links = %s, want url %s", rec.Body, share.URL)
	}
}

// The link in the list hands the draft out like a new one, so only those who may share the entry get it.
func TestPreviewListURLNeedsEditRight(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	c.previews.SetKey(bytes.Repeat([]byte{7}, 32))
	au, ed := withCookie(c.cookies["author"]), withCookie(c.cookies["editor"])
	if rec := c.do("POST", c.path("/pub-other/preview"), map[string]any{"kind": "share", "ttl": "24h"}, ed); rec.Code != http.StatusCreated {
		t.Fatalf("editor share = %d %s", rec.Code, rec.Body)
	}
	var rows []struct{ ID, URL string }
	rec := c.do("GET", c.path("/pub-other/previews"), nil, au)
	decode(t, rec, &rows)
	if len(rows) != 1 || rows[0].URL != "" {
		t.Fatalf("view-only list = %s, want the link without url", rec.Body)
	}
	decode(t, c.do("GET", c.path("/pub-other/previews"), nil, ed), &rows)
	if len(rows) != 1 || rows[0].URL == "" {
		t.Fatalf("editor list = %+v, want url", rows)
	}
}
