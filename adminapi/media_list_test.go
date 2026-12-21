package adminapi

import (
	"context"
	"image/color"
	"net/http"
	"strconv"
	"testing"

	"openholm.com/core/media"
)

type mediaPage struct {
	Items []MediaItem `json:"items"`
	Next  string      `json:"next"`
}

func pidsOfPage(p mediaPage) []string {
	out := make([]string, len(p.Items))
	for i, it := range p.Items {
		out[i] = it.PID
	}
	return out
}

func samePIDs(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// The picker's list: newest first, hidden and trashed files left out, filters by kind, name or alt, unused and
// the caller's recent uploads, paged by a cursor.
func TestMediaList(t *testing.T) {
	e := newEnvWith(t, "admin.example", mediaPerms, nil)
	a, b := e.site("a.example"), e.site("b.example")
	owner := e.user("owner@example.com", true)
	other := e.user("other@example.com", false)
	e.grant(other, a, "author")
	c := withCookie(e.signIn("owner@example.com", goodPw))
	ctx := context.Background()

	add := func(siteID int64, name, kind string, by int64, tag byte) media.Item {
		body := []byte{tag, 1, 2, 3}
		it := e.addMedia(siteID, name, kind, "application/octet-stream", body)
		if by != 0 {
			if _, err := e.db.ExecContext(ctx, `UPDATE core_media SET created_by = ? WHERE id = ?`, by, it.ID); err != nil {
				t.Fatal(err)
			}
		}
		return it
	}
	rack := add(a.ID, "homelab-rack.jpg", media.KindImage, owner.ID, 1)
	cv := add(a.ID, "cv.pdf", media.KindPDF, owner.ID, 2)
	logo := add(a.ID, "logo.svg", media.KindSVG, other.ID, 3)
	hidden := add(a.ID, "hidden.png", media.KindImage, owner.ID, 4)
	trashed := add(a.ID, "trashed.png", media.KindImage, owner.ID, 5)
	used := add(a.ID, "used.png", media.KindImage, owner.ID, 6)
	add(b.ID, "elsewhere.png", media.KindImage, owner.ID, 7)
	for q, args := range map[string][]any{
		`UPDATE core_media SET hidden = TRUE WHERE id = ?`:                                                                     {hidden.ID},
		`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`:                                               {trashed.ID},
		`INSERT INTO core_media_text (media_id, locale, alt) VALUES (?, 'uk', 'Стійка в шафі')`:                                {rack.ID},
		`INSERT INTO core_media_uses (site_id, media_id, owner, entry_id, path) VALUES (?, ?, 'entry', 'e1', '/fields/cover')`: {a.ID, used.ID},
		`UPDATE core_media SET created_at = '2026-01-01T00:00:00Z' WHERE id = ?`:                                               {cv.ID},
	} {
		if _, err := e.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(q, err)
		}
	}
	list := func(query string, opts ...reqOpt) mediaPage {
		t.Helper()
		rec := e.do("GET", "/sites/"+strconv.FormatInt(a.ID, 10)+"/media"+query, nil, opts...)
		if rec.Code != http.StatusOK {
			t.Fatalf("list %s = %d %s", query, rec.Code, rec.Body)
		}
		var p mediaPage
		decode(t, rec, &p)
		return p
	}

	if got := pidsOfPage(list("", c)); !samePIDs(got, []string{used.PID, logo.PID, cv.PID, rack.PID}) {
		t.Errorf("all = %v", got)
	}
	if got := pidsOfPage(list("?kind=image,svg", c)); !samePIDs(got, []string{used.PID, logo.PID, rack.PID}) {
		t.Errorf("images = %v", got)
	}
	if got := pidsOfPage(list("?q=RACK", c)); !samePIDs(got, []string{rack.PID}) {
		t.Errorf("by name = %v", got)
	}
	if got := pidsOfPage(list("?q=%D1%88%D0%B0%D1%84%D1%96", c)); !samePIDs(got, []string{rack.PID}) {
		t.Errorf("by alt = %v", got)
	}
	if got := pidsOfPage(list("?q=50%25", c)); len(got) != 0 {
		t.Errorf("a %% in the search matches literally: %v", got)
	}
	if got := pidsOfPage(list("?unused=true", c)); !samePIDs(got, []string{logo.PID, cv.PID, rack.PID}) {
		t.Errorf("unused = %v", got)
	}
	// Recent: what the caller uploaded in the last 7 days (cv is older).
	if got := pidsOfPage(list("?recent=true", c)); !samePIDs(got, []string{used.PID, rack.PID}) {
		t.Errorf("recent = %v", got)
	}

	first := list("?limit=2", c)
	if got := pidsOfPage(first); !samePIDs(got, []string{used.PID, logo.PID}) || first.Next == "" {
		t.Fatalf("page 1 = %v next %q", got, first.Next)
	}
	second := list("?limit=2&cursor="+first.Next, c)
	if got := pidsOfPage(second); !samePIDs(got, []string{cv.PID, rack.PID}) || second.Next != "" {
		t.Errorf("page 2 = %v next %q", got, second.Next)
	}
	wantProblem(t, e.do("GET", "/sites/"+strconv.FormatInt(a.ID, 10)+"/media?cursor=%21", nil, c), http.StatusUnprocessableEntity, "invalid_cursor")

	// The item answer carries texts and uses.
	it := list("?q=homelab", c).Items[0]
	if it.Text["uk"].Alt != "Стійка в шафі" || it.Name != "homelab-rack.jpg" {
		t.Errorf("item = %+v", it)
	}
	if u := list("?q=used", c).Items[0]; u.Uses != 1 {
		t.Errorf("uses = %d", u.Uses)
	}
}

// One file by pid, for a media field: any member of the site, hidden and trashed files included.
func TestMediaGet(t *testing.T) {
	e := newEnvWith(t, "admin.example", mediaPerms, nil)
	a, b := e.site("a.example"), e.site("b.example")
	viewer := e.user("viewer@example.com", false)
	e.setRole(viewer, a, e.roleWith("Viewer"))
	it := e.addMedia(a.ID, "cover.png", media.KindImage, "image/png", pngBytes(t, 4, 3, color.White))
	if _, err := e.db.Exec(`UPDATE core_media SET trashed_at = '2026-11-18T10:00:00Z' WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	vc := withCookie(e.signIn("viewer@example.com", goodPw))
	path := func(siteID int64, pid string) string {
		return "/sites/" + strconv.FormatInt(siteID, 10) + "/media/" + pid
	}

	rec := e.do("GET", path(a.ID, it.PID), nil, vc)
	var got MediaItem
	decode(t, rec, &got)
	if rec.Code != http.StatusOK || got.PID != it.PID || !got.Trashed || got.Name != "cover.png" {
		t.Errorf("get = %d %s", rec.Code, rec.Body)
	}
	wantProblem(t, e.do("GET", path(b.ID, it.PID), nil, vc), http.StatusForbidden, "forbidden")
	wantProblem(t, e.do("GET", path(a.ID, "000000000000"), nil, vc), http.StatusNotFound, "not_found")
}
