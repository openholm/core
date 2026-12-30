package adminapi

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/events"
	"openholm.com/core/menus"
	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// MenuItemOut is a stored menu item, with its page resolved in the asked language.
type MenuItemOut struct {
	ID     int64             `json:"id"`
	Parent int64             `json:"parent" doc:"0: top level"`
	Weight int               `json:"weight" doc:"Siblings sort by ascending weight, then label"`
	Kind   string            `json:"kind" enum:"page,link"`
	Type   string            `json:"type" doc:"page: the content type"`
	Doc    string            `json:"doc" doc:"page: the document id"`
	URL    string            `json:"url" doc:"link: a path (never given a language prefix) or an https:// URL"`
	Labels map[string]string `json:"labels" doc:"Per language; a page item without one shows the page title"`
	Hidden bool              `json:"hidden"`
	Href   string            `json:"href" doc:"The address the site links to in the asked language; empty for a page not live in it"`
	Title  string            `json:"title" doc:"page: the page title in the asked language"`
	Live   bool              `json:"live" doc:"page: live in the asked language (else the site leaves the item out); link: always true"`
}

// OrphanedMenuOut is a slot that holds items but that the site's theme does not declare.
type OrphanedMenuOut struct {
	Slot  string        `json:"slot"`
	Items []MenuItemOut `json:"items" nullable:"false"`
}

// MenuOut is one menu of a site.
type MenuOut struct {
	Slot     string            `json:"slot"`
	Label    string            `json:"label" doc:"From theme.json; the slot when the theme does not declare it"`
	Declared bool              `json:"declared" doc:"The site's theme declares the slot; items of other slots are kept, not shown"`
	Items    []MenuItemOut     `json:"items" nullable:"false" doc:"Each parent before its children, siblings in order"`
	Version  string            `json:"version" doc:"Names the stored items; a save that sends it is refused (409) once the menu changed"`
	Orphaned []OrphanedMenuOut `json:"orphaned" nullable:"false" doc:"Other slots with items the theme does not declare (Not in this theme)"`
}

// MenuItemIn is an item of a saved menu. A new item has a negative id other items may name as parent.
type MenuItemIn struct {
	ID     int64             `json:"id,omitempty" doc:"An item of this menu keeps its id; negative: a new item"`
	Parent int64             `json:"parent,omitempty" doc:"An id of this list; 0: top level"`
	Weight int               `json:"weight,omitempty"`
	Kind   string            `json:"kind" enum:"page,link"`
	Type   string            `json:"type,omitempty" maxLength:"100"`
	Doc    string            `json:"doc,omitempty" maxLength:"100"`
	URL    string            `json:"url,omitempty" maxLength:"2000"`
	Labels map[string]string `json:"labels,omitempty"`
	Hidden bool              `json:"hidden,omitempty"`
}

type menuIn struct {
	Site   int64  `path:"site"`
	Slot   string `path:"slot" maxLength:"64"`
	Locale string `query:"locale" doc:"Language of href and title; defaults to the site's default language"`
}

type putMenuIn struct {
	Site   int64  `path:"site"`
	Slot   string `path:"slot" maxLength:"64"`
	Locale string `query:"locale" doc:"Language of href and title; defaults to the site's default language"`
	Body   struct {
		Version string       `json:"version,omitempty" maxLength:"64" doc:"The version the editor started from; empty skips the check"`
		Items   []MenuItemIn `json:"items" maxItems:"500" nullable:"false"`
	}
}

type menuResp struct{ Body MenuOut }

// EntryMenuOut is where "Show in menu" put the entry's document.
type EntryMenuOut struct {
	InMenu bool   `json:"inMenu"`
	ItemID int64  `json:"itemId" doc:"0 when not in a menu"`
	Slot   string `json:"slot"`
	Parent int64  `json:"parent" doc:"0: top level"`
	Label  string `json:"label" doc:"In the entry's language; empty: the page title"`
	Weight int    `json:"weight"`
}

type entryMenuResp struct{ Body EntryMenuOut }

type putEntryMenuIn struct {
	Site int64  `path:"site"`
	Type string `path:"type"`
	ID   string `path:"id"`
	Body struct {
		Slot   string `json:"slot" maxLength:"64" doc:"A slot of the site's theme; empty takes the page out of the menus"`
		Parent int64  `json:"parent,omitempty" doc:"An item of that slot; the menu is at most 3 levels deep"`
		Label  string `json:"label,omitempty" maxLength:"200" doc:"In the entry's language; empty: the page title"`
		Weight int    `json:"weight,omitempty"`
	}
}

// menuSlots are the slots the site's themes (s.Themes) declare, the current theme's first; a slot several of them
// declare has the label of the first.
func (d Deps) menuSlots(s site.Site) []theme.MenuSlot {
	if d.MenuSlots == nil {
		return nil
	}
	var out []theme.MenuSlot
	for _, id := range s.Themes() {
		for _, m := range d.MenuSlots(id) {
			if _, ok := declared(out, m.Slot); !ok {
				out = append(out, m)
			}
		}
	}
	return out
}

func declared(slots []theme.MenuSlot, slot string) (theme.MenuSlot, bool) {
	for _, s := range slots {
		if s.Slot == slot {
			return s, true
		}
	}
	return theme.MenuSlot{}, false
}

// menuErr answers a refused menu change.
func menuErr(ctx context.Context, err error) error {
	var vv module.ValidationError
	switch {
	case errors.As(err, &vv):
		errs := make([]error, len(vv.Errors))
		for i, f := range vv.Errors {
			errs[i] = fieldErr(f.Pointer, f.Message)
		}
		return problem(http.StatusUnprocessableEntity, "invalid_menu", "the menu is not valid", errs...)
	case errors.Is(err, menus.ErrBadSlot):
		return problem(http.StatusNotFound, "not_found", "no such menu")
	case errors.Is(err, menus.ErrChanged):
		return problem(http.StatusConflict, "menu_changed", "the menu changed meanwhile; reload it")
	}
	return fail(ctx, "menus", err)
}

// menuBody is the menu of slot with the orphaned slots; ok is false when neither the theme nor the data has slot.
func menuBody(ctx context.Context, d Deps, s site.Site, slot, locale string) (MenuOut, bool, error) {
	slots := d.menuSlots(s)
	stored, err := d.Menus.Slots(ctx, s.ID)
	if err != nil {
		return MenuOut{}, false, err
	}
	decl, isDecl := declared(slots, slot)
	if !isDecl && !slices.Contains(stored, slot) {
		return MenuOut{}, false, nil
	}
	if locale == "" {
		locale = s.DefaultLocale
	}
	version := ""
	items := func(slot string) ([]MenuItemOut, error) {
		all, v, err := d.Menus.ItemsVersion(ctx, s.ID, slot)
		if err != nil {
			return nil, err
		}
		if version == "" {
			version = v // the asked slot is read first
		}
		out := make([]MenuItemOut, len(all))
		for i, it := range all {
			o := MenuItemOut{ID: it.ID, Parent: it.Parent, Weight: it.Weight, Kind: it.Kind, Type: it.Type, Doc: it.Doc,
				URL: it.URL, Labels: it.Labels, Hidden: it.Hidden}
			if it.Kind == menus.KindPage {
				if d.Pages != nil {
					o.Href, o.Title, o.Live = d.Pages(ctx, s.ID, it.Type, it.Doc, locale)
				}
			} else {
				o.Href, o.Live = it.URL, true
			}
			out[i] = o
		}
		return out, nil
	}
	m := MenuOut{Slot: slot, Label: slot, Declared: isDecl, Orphaned: []OrphanedMenuOut{}}
	if isDecl {
		m.Label = decl.Label
	}
	if m.Items, err = items(slot); err != nil {
		return MenuOut{}, false, err
	}
	m.Version = version
	for _, other := range stored {
		if _, ok := declared(slots, other); ok || other == slot {
			continue
		}
		o, err := items(other)
		if err != nil {
			return MenuOut{}, false, err
		}
		m.Orphaned = append(m.Orphaned, OrphanedMenuOut{Slot: other, Items: o})
	}
	return m, true, nil
}

// entryMenu is "Show in menu" of e, with the label in e's language.
func entryMenu(ctx context.Context, d Deps, typ string, e module.Entry) (EntryMenuOut, error) {
	it, ok, err := d.Menus.PageItem(ctx, e.SiteID, typ, e.DocID)
	if err != nil || !ok {
		return EntryMenuOut{}, err
	}
	return EntryMenuOut{InMenu: true, ItemID: it.ID, Slot: it.Slot, Parent: it.Parent, Label: it.Labels[e.Locale], Weight: it.Weight}, nil
}

func registerMenusOps(api huma.API, d Deps) {
	acc := Access{SitePerm: menus.PermEdit}
	menuAcc := Access{SitePerm: menus.PermEdit, Token: TokenSettings} // the menus themselves; "Show in menu" stays session-only
	tags := []string{"menus"}
	Register(api, menuAcc, huma.Operation{
		OperationID: "menus-get", Method: http.MethodGet, Path: "/sites/{site}/menus/{slot}", Tags: tags,
		Summary: "A menu of the site, with the slots the theme does not declare under orphaned",
	}, func(ctx context.Context, in *menuIn) (*menuResp, error) {
		st, _ := SiteFrom(ctx)
		m, ok, err := menuBody(ctx, d, st, in.Slot, in.Locale)
		if err != nil {
			return nil, fail(ctx, "menu", err)
		}
		if !ok {
			return nil, problem(http.StatusNotFound, "not_found", "no such menu")
		}
		return &menuResp{Body: m}, nil
	})

	Register(api, menuAcc, huma.Operation{
		OperationID: "menus-put", Method: http.MethodPut, Path: "/sites/{site}/menus/{slot}", Tags: tags,
		Summary: "Replace every item of a menu; it goes live at once (no drafts)",
	}, func(ctx context.Context, in *putMenuIn) (*menuResp, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		if _, ok, err := menuBody(ctx, d, st, in.Slot, in.Locale); err != nil || !ok {
			if err != nil {
				return nil, fail(ctx, "menu", err)
			}
			return nil, problem(http.StatusNotFound, "not_found", "no such menu")
		}
		items := make([]menus.Item, len(in.Body.Items))
		for i, it := range in.Body.Items {
			items[i] = menus.Item{ID: it.ID, Parent: it.Parent, Weight: it.Weight, Kind: it.Kind, Type: it.Type, Doc: it.Doc,
				URL: it.URL, Labels: it.Labels, Hidden: it.Hidden}
		}
		if err := d.Menus.SaveIf(ctx, st.ID, in.Slot, in.Body.Version, items, u.ID); err != nil {
			return nil, menuErr(ctx, err)
		}
		d.Events.Publish(ctx, events.Event{Name: events.MenusChanged, SiteID: st.ID})
		m, _, err := menuBody(ctx, d, st, in.Slot, in.Locale)
		if err != nil {
			return nil, fail(ctx, "menu", err)
		}
		return &menuResp{Body: m}, nil
	})

	const entry = "/sites/{site}/collections/{type}/entries/{id}/menu"
	// The entry is read through the collection, so the caller also needs to see the type.
	load := func(ctx context.Context, p entryPath) (collCall, module.Entry, error) {
		c, err := newCollCall(ctx, d, p.Type)
		if err != nil {
			return c, module.Entry{}, err
		}
		if err := c.needView(); err != nil {
			return c, module.Entry{}, err
		}
		e, err := c.def.Impl.Get(ctx, c.site.ID, p.ID)
		if err != nil {
			return c, module.Entry{}, c.entryErr(err)
		}
		return c, e, nil
	}
	Register(api, acc, huma.Operation{
		OperationID: "entries-menu-get", Method: http.MethodGet, Path: entry, Tags: []string{"entries"},
		Summary: "Show in menu: the menu item that points to the entry's page",
	}, func(ctx context.Context, in *entryPath) (*entryMenuResp, error) {
		_, e, err := load(ctx, *in)
		if err != nil {
			return nil, err
		}
		out, err := entryMenu(ctx, d, in.Type, e)
		if err != nil {
			return nil, fail(ctx, "entry menu", err)
		}
		return &entryMenuResp{Body: out}, nil
	})

	Register(api, acc, huma.Operation{
		OperationID: "entries-menu-put", Method: http.MethodPut, Path: entry, Tags: []string{"entries"},
		Summary: "Show in menu: put the entry's page in a menu, move it, or (empty slot) take it out; goes live at once",
	}, func(ctx context.Context, in *putEntryMenuIn) (*entryMenuResp, error) {
		c, e, err := load(ctx, entryPath{Site: in.Site, Type: in.Type, ID: in.ID})
		if err != nil {
			return nil, err
		}
		b := in.Body
		if _, ok := declared(d.menuSlots(c.site), b.Slot); b.Slot != "" && !ok {
			return nil, problem(http.StatusUnprocessableEntity, "invalid_menu", "the menu is not valid",
				fieldErr("/slot", "the site's theme has no such menu"))
		}
		p := menus.Placement{Slot: b.Slot, Parent: b.Parent, Weight: b.Weight, Label: b.Label}
		if err := d.Menus.SetPageItem(ctx, c.site.ID, in.Type, e.DocID, e.Locale, p, c.user.ID); err != nil {
			return nil, menuErr(ctx, err)
		}
		d.Events.Publish(ctx, events.Event{Name: events.MenusChanged, SiteID: c.site.ID})
		out, err := entryMenu(ctx, d, in.Type, e)
		if err != nil {
			return nil, fail(ctx, "entry menu", err)
		}
		return &entryMenuResp{Body: out}, nil
	})
}
