package menus

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"openholm.com/core/db"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

func newStore(t *testing.T) (*Store, site.Site) {
	t.Helper()
	ctx := context.Background()
	b, err := db.Open(ctx, db.Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
		t.Fatal(err)
	}
	s, err := site.NewStore(b).Create(ctx, site.CreateInput{Name: "S", Host: "s.localhost", DefaultLocale: "en", Theme: "t"})
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(b, func() time.Time { return time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC) }), s
}

func link(id, parent int64, weight int, label, url string) Item {
	return Item{ID: id, Parent: parent, Weight: weight, Kind: KindLink, URL: url, Labels: map[string]string{"en": label}}
}

func page(id, parent int64, weight int, doc string) Item {
	return Item{ID: id, Parent: parent, Weight: weight, Kind: KindPage, Type: "pages.page", Doc: doc}
}

func save(t *testing.T, st *Store, siteID int64, slot string, items ...Item) {
	t.Helper()
	if err := st.Save(context.Background(), siteID, slot, items, 0); err != nil {
		t.Fatal(err)
	}
}

// pages is a resolver over doc → locale → [url, title].
type pages map[string]map[string][2]string

func (p pages) resolve(_, doc, locale string) (string, string, bool) {
	v, ok := p[doc][locale]
	return v[0], v[1], ok
}

func links(t *testing.T, st *Store, s site.Site, slot, locale, current string, p pages) []module.MenuLink {
	t.Helper()
	tree, err := st.Tree(context.Background(), s.ID, slot)
	if err != nil {
		t.Fatal(err)
	}
	return Links(tree, s, locale, current, p.resolve)
}

func labels(ls []module.MenuLink) string {
	var out []string
	for _, l := range ls {
		s := l.Label
		if len(l.Children) > 0 {
			s += "(" + labels(l.Children) + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, ",")
}

// wantInvalid checks err is a ValidationError with a field error at ptr.
func wantInvalid(t *testing.T, err error, ptr string) {
	t.Helper()
	var ve module.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want a ValidationError at %s", err, ptr)
	}
	for _, f := range ve.Errors {
		if f.Pointer == ptr {
			return
		}
	}
	t.Fatalf("errors = %+v, want one at %s", ve.Errors, ptr)
}

func TestMenuWeights(t *testing.T) {
	st, s := newStore(t)
	save(t, st, s.ID, "header", link(-1, 0, 20, "Twenty", "/b"), link(-2, 0, 10, "Ten", "/a"),
		link(-3, 0, 20, "Also twenty", "/c"), link(-4, -1, 5, "Child five", "/d"), link(-5, -1, 1, "Child one", "/e"))
	// Ascending weight, then label.
	if got := labels(links(t, st, s, "header", "en", "", nil)); got != "Ten,Also twenty,Twenty(Child one,Child five)" {
		t.Errorf("order = %s", got)
	}
}

func TestMenuDepthLimit(t *testing.T) {
	st, s := newStore(t)
	ctx := context.Background()
	three := []Item{link(-1, 0, 0, "1", "/1"), link(-2, -1, 0, "2", "/2"), link(-3, -2, 0, "3", "/3")}
	save(t, st, s.ID, "header", three...)
	err := st.Save(ctx, s.ID, "header", append(three, link(-4, -3, 0, "4", "/4")), 0)
	wantInvalid(t, err, "/items/3/parent")

	// "Show in menu" cannot put a page under a third-level item either.
	tree, _ := st.Tree(ctx, s.ID, "header")
	third := tree[0].Children[0].Children[0].ID
	err = st.SetPageItem(ctx, s.ID, "pages.page", "doc-a", "en", Placement{Slot: "header", Parent: third}, 0)
	wantInvalid(t, err, "/parent")

	// Moving a page with a child under a second-level item makes the child a fourth level.
	if err := st.SetPageItem(ctx, s.ID, "pages.page", "doc-a", "en", Placement{Slot: "header"}, 0); err != nil {
		t.Fatal(err)
	}
	a, _, _ := st.PageItem(ctx, s.ID, "pages.page", "doc-a")
	items, _ := st.Items(ctx, s.ID, "header")
	items = append(items, link(-9, a.ID, 0, "under a", "/u"))
	if err := st.Save(ctx, s.ID, "header", items, 0); err != nil {
		t.Fatal(err)
	}
	second := tree[0].Children[0].ID
	err = st.SetPageItem(ctx, s.ID, "pages.page", "doc-a", "en", Placement{Slot: "header", Parent: second}, 0)
	wantInvalid(t, err, "/parent")
	if err := st.SetPageItem(ctx, s.ID, "pages.page", "doc-a", "en", Placement{Slot: "header", Parent: tree[0].ID}, 0); err != nil {
		t.Errorf("a page with a child under a top item (3 levels): %v", err)
	}
}

func TestMenuCycleRefused(t *testing.T) {
	st, s := newStore(t)
	ctx := context.Background()
	err := st.Save(ctx, s.ID, "header", []Item{link(-1, -2, 0, "a", "/a"), link(-2, -1, 0, "b", "/b")}, 0)
	wantInvalid(t, err, "/items/0/parent")
	err = st.Save(ctx, s.ID, "header", []Item{link(-1, -1, 0, "self", "/a")}, 0)
	wantInvalid(t, err, "/items/0/parent")

	// A page cannot move under its own child.
	if err := st.SetPageItem(ctx, s.ID, "pages.page", "doc-a", "en", Placement{Slot: "header"}, 0); err != nil {
		t.Fatal(err)
	}
	a, _, _ := st.PageItem(ctx, s.ID, "pages.page", "doc-a")
	save(t, st, s.ID, "header", Item{ID: a.ID, Kind: KindPage, Type: "pages.page", Doc: "doc-a"}, link(-1, a.ID, 0, "child", "/c"))
	items, _ := st.Items(ctx, s.ID, "header")
	err = st.SetPageItem(ctx, s.ID, "pages.page", "doc-a", "en", Placement{Slot: "header", Parent: items[1].ID}, 0)
	wantInvalid(t, err, "/parent")
}

func TestActiveTrail(t *testing.T) {
	st, s := newStore(t)
	save(t, st, s.ID, "header", page(-1, 0, 0, "d1"), page(-2, -1, 0, "d2"), page(-3, -2, 0, "d3"), page(-4, 0, 1, "d4"))
	p := pages{
		"d1": {"en": {"/1", "One"}}, "d2": {"en": {"/2", "Two"}},
		"d3": {"en": {"/3", "Three"}}, "d4": {"en": {"/4", "Four"}},
	}
	got := links(t, st, s, "header", "en", "d3", p)
	if len(got) != 2 {
		t.Fatalf("links = %+v", got)
	}
	l1 := got[0]
	l2 := l1.Children[0]
	l3 := l2.Children[0]
	if l1.Active || !l1.ActiveChild || l2.Active || !l2.ActiveChild || !l3.Active || l3.ActiveChild {
		t.Errorf("trail: 1 %v/%v, 2 %v/%v, 3 %v/%v", l1.Active, l1.ActiveChild, l2.Active, l2.ActiveChild, l3.Active, l3.ActiveChild)
	}
	if got[1].Active || got[1].ActiveChild {
		t.Errorf("other branch = %+v", got[1])
	}
	if l3.Label != "Three" || l3.URL != "/3" {
		t.Errorf("page item = %+v, want the page title and URL", l3)
	}
}

func TestMenuFollowsRename(t *testing.T) {
	st, s := newStore(t)
	save(t, st, s.ID, "header", page(-1, 0, 0, "d1"))
	p := pages{"d1": {"en": {"/about", "About"}}}
	if got := links(t, st, s, "header", "en", "d1", p); got[0].URL != "/about" || !got[0].Active {
		t.Fatalf("before = %+v", got)
	}
	p["d1"]["en"] = [2]string{"/about-me", "About me"} // the page's slug and title changed
	got := links(t, st, s, "header", "en", "d1", p)
	if got[0].URL != "/about-me" || got[0].Label != "About me" || !got[0].Active {
		t.Errorf("after rename = %+v, want the new URL and title, still Active", got[0])
	}
	// A label set for the language wins over the title.
	save(t, st, s.ID, "header", Item{Kind: KindPage, Type: "pages.page", Doc: "d1", Labels: map[string]string{"en": "Me"}})
	if got := links(t, st, s, "header", "en", "", p); got[0].Label != "Me" {
		t.Errorf("label = %q, want Me", got[0].Label)
	}
}

func TestUntranslatedItemSkipped(t *testing.T) {
	st, s := newStore(t)
	save(t, st, s.ID, "header", page(-1, 0, 0, "d1"), page(-2, -1, 0, "d2"), page(-3, 0, 1, "d3"),
		link(-4, 0, 2, "GitHub", "https://github.com/acme"))
	p := pages{
		"d1": {"en": {"/a", "A"}}, "d2": {"en": {"/b", "B"}, "uk": {"/uk/b", "Б"}},
		"d3": {"en": {"/c", "C"}, "uk": {"/uk/c", "В"}},
	}
	if got := labels(links(t, st, s, "header", "en", "", p)); got != "A(B),C,GitHub" {
		t.Errorf("en = %s", got)
	}
	// d1 has no live uk entry: it is skipped, its children with it; a link keeps the default language's label.
	if got := labels(links(t, st, s, "header", "uk", "", p)); got != "В,GitHub" {
		t.Errorf("uk = %s", got)
	}
	// A hidden item is not shown.
	hid := link(-5, 0, 3, "Hidden", "/h")
	hid.Hidden = true
	save(t, st, s.ID, "header", link(-4, 0, 2, "GitHub", "https://github.com/acme"), hid)
	if got := labels(links(t, st, s, "header", "en", "", p)); got != "GitHub" {
		t.Errorf("with a hidden item = %s", got)
	}
}

func TestLinkPathNotPrefixed(t *testing.T) {
	st, s := newStore(t)
	cv := link(-1, 0, 0, "CV", "/files/cv.pdf")
	cv.Labels["uk"] = "Резюме"
	save(t, st, s.ID, "header", cv, link(-2, 0, 1, "GitHub", "https://github.com/acme"),
		link(-3, 0, 2, "Self", "https://s.localhost/x"), page(-4, 0, 3, "d1"))
	p := pages{"d1": {"uk": {"/uk/pro-mene", "Про мене"}}}
	got := links(t, st, s, "header", "uk", "", p)
	if len(got) != 4 {
		t.Fatalf("links = %+v", got)
	}
	if got[0].URL != "/files/cv.pdf" || got[0].Label != "Резюме" || got[0].External {
		t.Errorf("path link = %+v, want the path as typed", got[0])
	}
	if !got[1].External || got[1].URL != "https://github.com/acme" {
		t.Errorf("github = %+v, want External", got[1])
	}
	if got[2].External {
		t.Errorf("a URL on the site's own host = %+v, want not External", got[2])
	}
	if got[3].URL != "/uk/pro-mene" {
		t.Errorf("page = %+v, want the language's URL", got[3])
	}
}

func TestLinkValidation(t *testing.T) {
	st, s := newStore(t)
	ctx := context.Background()
	for _, u := range []string{"javascript:alert(1)", "//evil.example/x", "http://example.com", "https://", "files/x", "/a b"} {
		err := st.Save(ctx, s.ID, "header", []Item{link(-1, 0, 0, "x", u)}, 0)
		wantInvalid(t, err, "/items/0/url")
	}
	err := st.Save(ctx, s.ID, "header", []Item{{Kind: KindLink, URL: "/x"}}, 0)
	wantInvalid(t, err, "/items/0/labels")
	err = st.Save(ctx, s.ID, "header", []Item{{Kind: KindPage, Type: "pages.page"}}, 0)
	wantInvalid(t, err, "/items/0/doc")
	err = st.Save(ctx, s.ID, "header", []Item{{Kind: "module"}}, 0)
	wantInvalid(t, err, "/items/0/kind")
	err = st.Save(ctx, s.ID, "header", []Item{link(-1, 0, 0, "a", "/a"), link(-1, 0, 0, "b", "/b")}, 0)
	wantInvalid(t, err, "/items/1/id")
	err = st.Save(ctx, s.ID, "header", []Item{link(-1, 7, 0, "a", "/a")}, 0)
	wantInvalid(t, err, "/items/0/parent")
	err = st.Save(ctx, s.ID, "header", []Item{link(-1, 0, 0, "a", "/a"), {ID: -2, Kind: KindLink, URL: "/b", Labels: map[string]string{"EN": "b"}}}, 0)
	wantInvalid(t, err, "/items/1/labels/EN")
	if err := st.Save(ctx, s.ID, "Bad slot", nil, 0); err == nil {
		t.Error("bad slot name saved")
	}
}

func TestSaveKeepsIDs(t *testing.T) {
	st, s := newStore(t)
	ctx := context.Background()
	save(t, st, s.ID, "header", link(-1, 0, 0, "a", "/a"), link(-2, -1, 0, "b", "/b"))
	save(t, st, s.ID, "footer", link(-1, 0, 0, "f", "/f"))
	items, _ := st.Items(ctx, s.ID, "header")
	if len(items) != 2 || items[1].Parent != items[0].ID || items[0].ID <= 0 {
		t.Fatalf("items = %+v", items)
	}
	a, b := items[0], items[1]
	// b moves to the top with a new child; a is dropped.
	save(t, st, s.ID, "header", Item{ID: b.ID, Kind: KindLink, URL: "/b2", Labels: map[string]string{"en": "b"}}, link(-1, b.ID, 0, "c", "/c"))
	items, _ = st.Items(ctx, s.ID, "header")
	if len(items) != 2 || items[0].ID != b.ID || items[0].URL != "/b2" || items[0].Parent != 0 || items[1].Parent != b.ID {
		t.Errorf("after save = %+v", items)
	}
	// An id of another slot or a removed item is refused.
	foot, _ := st.Items(ctx, s.ID, "footer")
	for _, id := range []int64{a.ID, foot[0].ID} {
		err := st.Save(ctx, s.ID, "header", []Item{link(id, 0, 0, "x", "/x")}, 0)
		wantInvalid(t, err, "/items/0/id")
	}
	if slots, _ := st.Slots(ctx, s.ID); strings.Join(slots, ",") != "footer,header" {
		t.Errorf("slots = %v", slots)
	}
}

// A saved item that keeps its id keeps it, and a new item gets an id of its own, whatever the order in the request.
func TestMenuItemKeepsGivenID(t *testing.T) {
	st, s := newStore(t)
	ctx := context.Background()
	save(t, st, s.ID, "footer", link(-1, 0, 0, "f", "/f"))
	save(t, st, s.ID, "header", link(-1, 0, 0, "a", "/a"), link(-2, 0, 1, "b", "/b"))
	items, _ := st.Items(ctx, s.ID, "header")
	if len(items) != 2 {
		t.Fatalf("items = %+v", items)
	}
	keep := items[0].ID
	// The new item comes first: it must not take the id the kept one still holds.
	save(t, st, s.ID, "header", link(-1, 0, 0, "n", "/n"), Item{ID: keep, Weight: 1, Kind: KindLink, URL: "/a2", Labels: map[string]string{"en": "a"}})
	items, _ = st.Items(ctx, s.ID, "header")
	if len(items) != 2 {
		t.Fatalf("after save = %+v", items)
	}
	byURL := map[string]Item{}
	for _, it := range items {
		byURL[it.URL] = it
	}
	if got := byURL["/a2"].ID; got != keep {
		t.Errorf("kept item id = %d, want %d", got, keep)
	}
	if n := byURL["/n"].ID; n <= 0 || n == keep {
		t.Errorf("new item id = %d, want a fresh positive id other than %d", n, keep)
	}
}

// Items written with ids of their own (an import, a copy of the database) do not make a later new item collide with
// them: on Postgres the id sequence knows nothing of such rows until Save moves it past them.
func TestNewItemAfterExplicitIDs(t *testing.T) {
	st, s := newStore(t)
	ctx := context.Background()
	for _, id := range []int64{1, 2} {
		if _, err := st.db.ExecContext(ctx, `INSERT INTO core_menu_items (id, site_id, slot, weight, kind, url, labels, updated_at)
			VALUES (?, ?, 'header', ?, 'link', '/x', '{"en":"x"}', '2026-11-17T10:00:00Z')`, id, s.ID, id); err != nil {
			t.Fatal(err)
		}
	}
	save(t, st, s.ID, "header", link(-1, 0, 0, "n", "/n"), link(1, 0, 1, "a", "/a"), link(2, 0, 2, "b", "/b"))
	save(t, st, s.ID, "footer", link(-1, 0, 0, "f", "/f"))
	seen := map[int64]bool{}
	for _, slot := range []string{"header", "footer"} {
		items, err := st.Items(ctx, s.ID, slot)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if seen[it.ID] {
				t.Errorf("id %d twice", it.ID)
			}
			seen[it.ID] = true
		}
	}
	if len(seen) != 4 || !seen[1] || !seen[2] {
		t.Errorf("ids = %v, want 1, 2 and two new ones", seen)
	}
}

func TestSetPageItem(t *testing.T) {
	st, s := newStore(t)
	ctx := context.Background()
	if _, ok, err := st.PageItem(ctx, s.ID, "pages.page", "d1"); ok || err != nil {
		t.Fatalf("before: ok %v err %v", ok, err)
	}
	if err := st.SetPageItem(ctx, s.ID, "pages.page", "d1", "en", Placement{Slot: "header", Weight: 5, Label: "Home"}, 0); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPageItem(ctx, s.ID, "pages.page", "d1", "uk", Placement{Slot: "header", Weight: 7, Label: "Головна"}, 0); err != nil {
		t.Fatal(err)
	}
	it, ok, err := st.PageItem(ctx, s.ID, "pages.page", "d1")
	if err != nil || !ok || it.Slot != "header" || it.Weight != 7 || it.Labels["en"] != "Home" || it.Labels["uk"] != "Головна" {
		t.Fatalf("item = %+v %v %v", it, ok, err)
	}
	// An empty label goes back to the title for that language only.
	if err := st.SetPageItem(ctx, s.ID, "pages.page", "d1", "en", Placement{Slot: "header", Weight: 7}, 0); err != nil {
		t.Fatal(err)
	}
	it, _, _ = st.PageItem(ctx, s.ID, "pages.page", "d1")
	if _, has := it.Labels["en"]; has || it.Labels["uk"] != "Головна" {
		t.Errorf("labels = %v", it.Labels)
	}
	// Moving to another slot takes the children along.
	items, _ := st.Items(ctx, s.ID, "header")
	save(t, st, s.ID, "header", append(items, link(-1, it.ID, 0, "child", "/c"))...)
	if err := st.SetPageItem(ctx, s.ID, "pages.page", "d1", "en", Placement{Slot: "footer"}, 0); err != nil {
		t.Fatal(err)
	}
	if h, _ := st.Items(ctx, s.ID, "header"); len(h) != 0 {
		t.Errorf("header after the move = %+v", h)
	}
	if f, _ := st.Items(ctx, s.ID, "footer"); len(f) != 2 || f[1].Parent != it.ID {
		t.Errorf("footer after the move = %+v", f)
	}
	// Removing the page lifts its children to its place.
	if err := st.SetPageItem(ctx, s.ID, "pages.page", "d1", "en", Placement{}, 0); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.PageItem(ctx, s.ID, "pages.page", "d1"); ok {
		t.Error("page still in a menu")
	}
	if f, _ := st.Items(ctx, s.ID, "footer"); len(f) != 1 || f[0].Parent != 0 || f[0].Labels["en"] != "child" {
		t.Errorf("footer after the removal = %+v", f)
	}
	// A parent from another slot is refused.
	err = st.SetPageItem(ctx, s.ID, "pages.page", "d2", "en", Placement{Slot: "header", Parent: f0(t, st, s.ID)}, 0)
	wantInvalid(t, err, "/parent")
	err = st.SetPageItem(ctx, s.ID, "pages.page", "d2", "en", Placement{Slot: "Bad"}, 0)
	wantInvalid(t, err, "/slot")
}

func f0(t *testing.T, st *Store, siteID int64) int64 {
	t.Helper()
	f, err := st.Items(context.Background(), siteID, "footer")
	if err != nil || len(f) == 0 {
		t.Fatalf("footer = %+v %v", f, err)
	}
	return f[0].ID
}

func TestSaveIfVersion(t *testing.T) {
	s, st := newStore(t)
	ctx := context.Background()
	if err := s.Save(ctx, st.ID, "header", []Item{link(-1, 0, 0, "A", "/a")}, 0); err != nil {
		t.Fatal(err)
	}
	items, _ := s.Items(ctx, st.ID, "header")
	v1 := Version(items)
	if v1 == "" || v1 == Version(nil) {
		t.Fatalf("version = %q, want one of its own", v1)
	}
	// "Show in menu" changes the slot meanwhile: the editor's version is stale.
	if err := s.SetPageItem(ctx, st.ID, "pages.page", "d1", "en", Placement{Slot: "header"}, 0); err != nil {
		t.Fatal(err)
	}
	err := s.SaveIf(ctx, st.ID, "header", v1, []Item{link(items[0].ID, 0, 0, "A2", "/a")}, 0)
	if !errors.Is(err, ErrChanged) {
		t.Fatalf("stale save = %v, want ErrChanged", err)
	}
	if now, _ := s.Items(ctx, st.ID, "header"); len(now) != 2 {
		t.Errorf("after the refused save = %+v, want both items kept", now)
	}
	now, _ := s.Items(ctx, st.ID, "header")
	if err := s.SaveIf(ctx, st.ID, "header", Version(now), now, 0); err != nil {
		t.Errorf("save with the current version = %v", err)
	}
	// An empty version skips the check.
	if err := s.SaveIf(ctx, st.ID, "header", "", nil, 0); err != nil {
		t.Errorf("unchecked save = %v", err)
	}
}

// The version the editor reads and the one a save checks come from the same rows, even when the tree leaves a
// stored row out (deeper than MaxDepth).
func TestItemsVersionMatchesSave(t *testing.T) {
	s, st := newStore(t)
	ctx := context.Background()
	chain := []Item{link(-1, 0, 0, "A", "/a"), link(-2, -1, 0, "B", "/b"), link(-3, -2, 0, "C", "/c")}
	if err := s.Save(ctx, st.ID, "header", chain, 0); err != nil {
		t.Fatal(err)
	}
	items, _ := s.Items(ctx, st.ID, "header")
	if _, err := s.db.ExecContext(ctx, `INSERT INTO core_menu_items (site_id, slot, parent_id, weight, kind, url, labels, updated_at)
		VALUES (?, 'header', ?, 0, 'link', '/d', '{"en":"D"}', '2026-11-17T10:00:00Z')`, st.ID, items[2].ID); err != nil {
		t.Fatal(err)
	}
	shown, version, err := s.ItemsVersion(ctx, st.ID, "header")
	if err != nil {
		t.Fatal(err)
	}
	if len(shown) != 3 {
		t.Errorf("items = %d, want the three the tree keeps", len(shown))
	}
	if err := s.SaveIf(ctx, st.ID, "header", version, shown, 0); err != nil {
		t.Errorf("save with the version read alongside = %v", err)
	}
}

// Save records the access token of the actor in ctx on every item it writes, and a later session write clears it.
func TestSaveRecordsToken(t *testing.T) {
	s, st := newStore(t)
	ctx := context.Background()
	tokens := func() []int64 {
		t.Helper()
		rows, err := s.db.Query(`SELECT COALESCE(updated_by_token, 0) FROM core_menu_items WHERE site_id = ? ORDER BY id`, st.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			out = append(out, id)
		}
		return out
	}
	items := []Item{link(0, 0, 0, "A", "/a"), link(0, 0, 1, "B", "/b")}
	if err := s.Save(module.WithActor(ctx, module.Actor{TokenID: 9}), st.ID, "header", items, 0); err != nil {
		t.Fatal(err)
	}
	if got := tokens(); len(got) != 2 || got[0] != 9 || got[1] != 9 {
		t.Errorf("after a token write: updated_by_token = %v, want 9 9", got)
	}
	if err := s.Save(module.WithActor(ctx, module.Actor{}), st.ID, "header", items, 0); err != nil {
		t.Fatal(err)
	}
	if got := tokens(); len(got) != 2 || got[0] != 0 || got[1] != 0 {
		t.Errorf("after a session write: updated_by_token = %v, want NULL", got)
	}
}
