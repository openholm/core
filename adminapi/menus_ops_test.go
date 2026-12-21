package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"openholm.com/core/menus"
	"openholm.com/core/module"
)

type menuItemRow struct {
	ID     int64             `json:"id"`
	Parent int64             `json:"parent"`
	Weight int               `json:"weight"`
	Kind   string            `json:"kind"`
	Type   string            `json:"type"`
	Doc    string            `json:"doc"`
	URL    string            `json:"url"`
	Labels map[string]string `json:"labels"`
	Hidden bool              `json:"hidden"`
	Href   string            `json:"href"`
	Title  string            `json:"title"`
	Live   bool              `json:"live"`
}

type menuRow struct {
	Slot     string        `json:"slot"`
	Label    string        `json:"label"`
	Declared bool          `json:"declared"`
	Items    []menuItemRow `json:"items"`
	Orphaned []struct {
		Slot  string        `json:"slot"`
		Items []menuItemRow `json:"items"`
	} `json:"orphaned"`
}

func (c *collEnv) menuPath(slot string) string {
	return fmt.Sprintf("/sites/%d/menus/%s", c.s1.ID, slot)
}

func (c *collEnv) menu(who, path string) menuRow {
	c.t.Helper()
	rec := c.do("GET", path, nil, withCookie(c.cookies[who]))
	if rec.Code != 200 {
		c.t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
	}
	var m menuRow
	decode(c.t, rec, &m)
	return m
}

func TestMenusPutAndGet(t *testing.T) {
	c := newCollEnv(t)
	c.pages["d1"] = map[string][2]string{"en": {"/about", "About"}}
	body := map[string]any{"items": []map[string]any{
		{"id": -1, "kind": "page", "type": "pages.page", "doc": "d1", "weight": 1},
		{"id": -2, "parent": -1, "kind": "link", "url": "/files/cv.pdf", "labels": map[string]string{"en": "CV"}},
	}}
	rec := c.do("PUT", c.menuPath("header"), body, withCookie(c.cookies["editor"]))
	if rec.Code != 200 {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	var m menuRow
	decode(t, rec, &m)
	if m.Slot != "header" || m.Label != "Header" || !m.Declared || len(m.Items) != 2 {
		t.Fatalf("answer = %+v", m)
	}
	pg, cv := m.Items[0], m.Items[1]
	if pg.ID <= 0 || cv.Parent != pg.ID || pg.Href != "/about" || pg.Title != "About" || !pg.Live || cv.Href != "/files/cv.pdf" {
		t.Errorf("items = %+v", m.Items)
	}
	// In a language the page is not live in, the item says so.
	uk := c.menu("editor", c.menuPath("header")+"?locale=uk")
	if uk.Items[0].Live || uk.Items[0].Href != "" {
		t.Errorf("uk page item = %+v", uk.Items[0])
	}

	// Someone without menus.edit is refused.
	wantProblem(t, c.do("GET", c.menuPath("header"), nil, withCookie(c.cookies["author"])), 403, "forbidden")
	wantProblem(t, c.do("PUT", c.menuPath("header"), body, withCookie(c.cookies["author"])), 403, "forbidden")
	// A slot neither the theme nor the data knows.
	wantProblem(t, c.do("GET", c.menuPath("sidebar"), nil, withCookie(c.cookies["editor"])), 404, "not_found")
	wantProblem(t, c.do("PUT", c.menuPath("sidebar"), body, withCookie(c.cookies["editor"])), 404, "not_found")
}

func TestMenuDepthLimitAPI(t *testing.T) {
	c := newCollEnv(t)
	item := func(id, parent int) map[string]any {
		return map[string]any{"id": id, "parent": parent, "kind": "link", "url": "/x", "labels": map[string]string{"en": "x"}}
	}
	body := map[string]any{"items": []map[string]any{item(-1, 0), item(-2, -1), item(-3, -2), item(-4, -3)}}
	p := wantProblem(t, c.do("PUT", c.menuPath("header"), body, withCookie(c.cookies["editor"])), 422, "invalid_menu")
	wantLocation(t, p, "/items/3/parent")
	body = map[string]any{"items": []map[string]any{{"kind": "link", "url": "javascript:alert(1)", "labels": map[string]string{"en": "x"}}}}
	p = wantProblem(t, c.do("PUT", c.menuPath("header"), body, withCookie(c.cookies["editor"])), 422, "invalid_menu")
	wantLocation(t, p, "/items/0/url")
}

func TestOrphanedSlotKept(t *testing.T) {
	c := newCollEnv(t)
	ctx := context.Background()
	// Items of a slot from an earlier theme.
	err := c.menus.Save(ctx, c.s1.ID, "sidebar", []menus.Item{{Kind: menus.KindLink, URL: "/old", Labels: map[string]string{"en": "Old"}}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	m := c.menu("editor", c.menuPath("header"))
	if len(m.Items) != 0 || len(m.Orphaned) != 1 || m.Orphaned[0].Slot != "sidebar" || m.Orphaned[0].Items[0].URL != "/old" {
		t.Fatalf("header = %+v, want sidebar under orphaned", m)
	}
	// The manifest names it too, so the screen reaches it even under a theme without slots.
	var man struct {
		OrphanedMenus []string `json:"orphanedMenus"`
	}
	decode(t, c.do("GET", fmt.Sprintf("/sites/%d/manifest", c.s1.ID), nil, withCookie(c.cookies["editor"])), &man)
	if len(man.OrphanedMenus) != 1 || man.OrphanedMenus[0] != "sidebar" {
		t.Errorf("manifest orphanedMenus = %v, want [sidebar]", man.OrphanedMenus)
	}
	// The orphaned slot can be opened and emptied.
	sb := c.menu("editor", c.menuPath("sidebar"))
	if sb.Declared || len(sb.Items) != 1 || len(sb.Orphaned) != 0 {
		t.Errorf("sidebar = %+v", sb)
	}
	rec := c.do("PUT", c.menuPath("sidebar"), map[string]any{"items": []any{}}, withCookie(c.cookies["editor"]))
	if rec.Code != 200 {
		t.Fatalf("PUT sidebar = %d %s", rec.Code, rec.Body)
	}
	if m := c.menu("editor", c.menuPath("header")); len(m.Orphaned) != 0 {
		t.Errorf("orphaned after emptying = %+v", m.Orphaned)
	}
}

type entryMenuRow struct {
	InMenu bool   `json:"inMenu"`
	ItemID int64  `json:"itemId"`
	Slot   string `json:"slot"`
	Parent int64  `json:"parent"`
	Label  string `json:"label"`
	Weight int    `json:"weight"`
}

func TestEntryMenu(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	uk := module.Entry{ID: "home-uk", DocID: "doc-home", SiteID: c.s1.ID, Locale: "uk", Slug: "home", Status: "published", Fields: json.RawMessage(`{"title":"Головна"}`)}
	c.put(uk)
	home, _ := c.fc.Get(context.Background(), c.s1.ID, "home")
	home.DocID = "doc-home"
	c.fc.put(home)

	get := func(id string) entryMenuRow {
		t.Helper()
		rec := c.do("GET", c.path("/"+id+"/menu"), nil, withCookie(c.cookies["editor"]))
		if rec.Code != 200 {
			t.Fatalf("GET menu = %d %s", rec.Code, rec.Body)
		}
		var r entryMenuRow
		decode(t, rec, &r)
		return r
	}
	put := func(who, id string, body map[string]any) entryMenuRow {
		t.Helper()
		rec := c.do("PUT", c.path("/"+id+"/menu"), body, withCookie(c.cookies[who]))
		if rec.Code != 200 {
			t.Fatalf("PUT menu = %d %s", rec.Code, rec.Body)
		}
		var r entryMenuRow
		decode(t, rec, &r)
		return r
	}
	if r := get("home"); r.InMenu {
		t.Fatalf("before = %+v", r)
	}
	r := put("editor", "home", map[string]any{"slot": "header", "label": "Home", "weight": 3})
	if !r.InMenu || r.Slot != "header" || r.Label != "Home" || r.Weight != 3 || r.ItemID <= 0 {
		t.Errorf("after PUT = %+v", r)
	}
	// The uk entry is the same document: same item, its own label.
	put("editor", "home-uk", map[string]any{"slot": "header", "label": "Дім", "weight": 3})
	if r := get("home"); r.Label != "Home" {
		t.Errorf("en label = %+v", r)
	}
	if r := get("home-uk"); r.Label != "Дім" {
		t.Errorf("uk label = %+v", r)
	}
	items, _ := c.menus.Items(context.Background(), c.s1.ID, "header")
	if len(items) != 1 || items[0].Doc != "doc-home" || items[0].Type != "pages.page" {
		t.Errorf("stored = %+v", items)
	}

	// A slot the theme does not declare; a parent too deep.
	p := wantProblem(t, c.do("PUT", c.path("/home/menu"), map[string]any{"slot": "sidebar"}, withCookie(c.cookies["editor"])), 422, "invalid_menu")
	wantLocation(t, p, "/slot")
	// Without menus.edit, or without the right to see the collection.
	wantProblem(t, c.do("GET", c.path("/home/menu"), nil, withCookie(c.cookies["author"])), 403, "forbidden")
	if _, err := c.auth.CreateRole(context.Background(), "Menus only", []string{"menus.edit"}); err != nil {
		t.Fatal(err)
	}
	mu := c.user("menus@site.test", false)
	id := c.roleIDByName("Menus only")
	if err := c.auth.SetSiteRole(context.Background(), mu.ID, c.s1.ID, &id); err != nil {
		t.Fatal(err)
	}
	c.cookies["menus"] = c.signIn("menus@site.test", goodPw)
	wantProblem(t, c.do("GET", c.path("/home/menu"), nil, withCookie(c.cookies["menus"])), 403, "forbidden")
	wantProblem(t, c.do("GET", c.path("/nope/menu"), nil, withCookie(c.cookies["editor"])), 404, "not_found")

	// An empty slot takes the page out of the menus.
	if r := put("editor", "home", map[string]any{"slot": ""}); r.InMenu {
		t.Errorf("after removal = %+v", r)
	}
}

func TestMenuVersionConflict(t *testing.T) {
	c := newCollEnv(t)
	c.seed()
	link := map[string]any{"id": -1, "kind": "link", "url": "/x", "labels": map[string]string{"en": "X"}}
	rec := c.do("PUT", c.menuPath("header"), map[string]any{"items": []any{link}}, withCookie(c.cookies["editor"]))
	if rec.Code != 200 {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	var m struct {
		Version string `json:"version"`
	}
	decode(t, rec, &m)
	if m.Version == "" {
		t.Fatal("PUT answered no version")
	}
	// "Show in menu" adds the home page meanwhile.
	if rec := c.do("PUT", c.path("/home/menu"), map[string]any{"slot": "header"}, withCookie(c.cookies["editor"])); rec.Code != 200 {
		t.Fatalf("show in menu = %d %s", rec.Code, rec.Body)
	}
	stale := map[string]any{"version": m.Version, "items": []any{link}}
	wantProblem(t, c.do("PUT", c.menuPath("header"), stale, withCookie(c.cookies["editor"])), 409, "menu_changed")
	if got := c.menu("editor", c.menuPath("header")); len(got.Items) != 2 {
		t.Errorf("items after the refused save = %+v", got.Items)
	}
	var fresh struct {
		Version string `json:"version"`
	}
	decode(t, c.do("GET", c.menuPath("header"), nil, withCookie(c.cookies["editor"])), &fresh)
	ok := map[string]any{"version": fresh.Version, "items": []any{link}}
	if rec := c.do("PUT", c.menuPath("header"), ok, withCookie(c.cookies["editor"])); rec.Code != 200 {
		t.Errorf("PUT with the current version = %d %s", rec.Code, rec.Body)
	}
}
