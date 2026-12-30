package adminapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// PermThemes lets a role switch the site's theme and edit its settings.
const PermThemes = "themes.manage"

// ModulesOffError is Deps.SwitchTheme's refusal: the theme needs modules that are off on the site and were not
// listed to be switched on.
type ModulesOffError struct{ Modules []string }

func (e *ModulesOffError) Error() string {
	return "the theme needs modules that are off on this site: " + strings.Join(e.Modules, ", ")
}

// NotNeededError is Deps.SwitchTheme's refusal of modules in enableModules that the theme does not require or that
// are on already: a theme switch switches on only what the theme needs.
type NotNeededError struct{ Modules []string }

func (e *NotNeededError) Error() string {
	return "the theme does not need these modules switched on: " + strings.Join(e.Modules, ", ")
}

// modulesOffInfo carries the modules into the problem answer.
type modulesOffInfo struct{ modules []string }

func (modulesOffInfo) Error() string { return "modules off" }

// ThemeState is the Theme section: the site's theme, the compiled themes, the active theme's settings group and the
// theme test.
type ThemeState struct {
	Current  ThemeOut          `json:"current"`
	Themes   []ThemeOut        `json:"themes" nullable:"false" doc:"Every compiled theme, by id"`
	Settings *SettingsGroupOut `json:"settings,omitempty" doc:"The active theme's settings; absent when it declares none. Saved with settings-put"`
	Locales  []SiteLocaleOut   `json:"locales" nullable:"false" doc:"The site's languages, default first: the per-language theme fields (locales-list needs site.settings)"`
	Test     *ThemeTestOut     `json:"test" doc:"The theme test, draft or running; null without one"`
	// TestSettings are the settings of the test's themes, apart from the current one's in Settings.
	TestSettings []SettingsGroupOut `json:"testSettings" nullable:"false" doc:"The settings of the test's themes that have any, in the test's order"`
}

// ThemeImpact says what a switch to another theme changes on the site.
type ThemeImpact struct {
	PagesWithUnavailableBlocks int      `json:"pagesWithUnavailableBlocks" doc:"Documents, draft or live, holding a block of another theme the new theme lacks"`
	LostMenuSlots              []string `json:"lostMenuSlots" nullable:"false" doc:"Menu slots of the current theme the new theme does not declare"`
	// PagesWithHiddenErrors: values the current theme hides (supports) are only warned about when their schema
	// refuses them; with a theme that shows them they stop the publish and may break the page.
	PagesWithHiddenErrors int `json:"pagesWithHiddenErrors" doc:"Documents whose draft holds a value the current theme hides with a schema error that the new theme shows: fix them before switching"`
	// The pages behind the two counts, one row per language version (so there may be more rows than documents). Those
	// of a type the caller may not view are only counted, in the Restricted numbers.
	BlockPages                 []ImpactPage `json:"blockPages" nullable:"false" doc:"The pages of pagesWithUnavailableBlocks with the blocks that stop showing, per language"`
	BlockPagesRestricted       int          `json:"blockPagesRestricted" doc:"Documents of pagesWithUnavailableBlocks you may not view: counted, not listed"`
	HiddenErrorPages           []ImpactPage `json:"hiddenErrorPages" nullable:"false" doc:"The pages of pagesWithHiddenErrors with the fields and blocks to fix, per language"`
	HiddenErrorPagesRestricted int          `json:"hiddenErrorPagesRestricted" doc:"Documents of pagesWithHiddenErrors you may not view: counted, not listed"`
}

// ImpactPage is one language version of a document a theme switch affects.
type ImpactPage struct {
	Type     string   `json:"type" doc:"The content type"`
	Doc      string   `json:"doc"`
	Entry    string   `json:"entry"`
	Locale   string   `json:"locale"`
	Title    string   `json:"title" doc:"Empty when it has none"`
	Items    []string `json:"items" nullable:"false" doc:"Labels of the blocks or fields concerned, each once"`
	LiveOnly bool     `json:"liveOnly" doc:"The blocks are only in the published version: the draft no longer holds them"`
}

type themeStateOut struct{ Body ThemeState }
type themeImpactOut struct{ Body ThemeImpact }

type themeImpactIn struct {
	Site int64  `path:"site"`
	To   string `query:"to" required:"true" doc:"The theme to switch to"`
}

type putThemeIn struct {
	Site int64 `path:"site"`
	Body struct {
		Theme         string   `json:"theme" minLength:"1" maxLength:"100"`
		EnableModules []string `json:"enableModules,omitempty" maxItems:"50" doc:"Modules to switch on first, for a theme that needs them"`
	}
}

// themeManifests are the compiled themes by id.
func (d Deps) themeManifests() map[string]theme.Manifest {
	out := map[string]theme.Manifest{}
	if d.Themes != nil {
		for _, m := range d.Themes() {
			out[m.ID] = m
		}
	}
	return out
}

// themeOut is m as the site has it: the modules it requires that are off there are missing.
func (d Deps) themeOut(ctx context.Context, siteID int64, m theme.Manifest) (ThemeOut, error) {
	out := ThemeOut{ID: m.ID, Name: cmp.Or(m.Name, m.ID), Version: m.Version, Description: m.Description, MissingModules: []string{}}
	for _, name := range slices.Sorted(maps.Keys(m.Requires.Modules)) {
		if d.ModuleOn == nil {
			break
		}
		on, err := d.ModuleOn(ctx, siteID, name)
		if err != nil {
			return ThemeOut{}, err
		}
		if !on {
			out.MissingModules = append(out.MissingModules, name)
		}
	}
	return out, nil
}

func (d Deps) themeState(ctx context.Context, siteID int64) (ThemeState, error) {
	s, err := d.Sites.ByID(ctx, siteID)
	if err != nil {
		return ThemeState{}, err
	}
	all := d.themeManifests()
	st := ThemeState{Themes: []ThemeOut{}, Current: ThemeOut{ID: s.Theme, Name: s.Theme, MissingModules: []string{}},
		Locales: make([]SiteLocaleOut, len(s.Locales)), TestSettings: []SettingsGroupOut{}}
	for i, l := range s.Locales {
		st.Locales[i] = SiteLocaleOut{Code: l.Code, Hidden: l.Hidden}
	}
	for _, id := range slices.Sorted(maps.Keys(all)) {
		o, err := d.themeOut(ctx, siteID, all[id])
		if err != nil {
			return ThemeState{}, err
		}
		st.Themes = append(st.Themes, o)
		if id == s.Theme {
			st.Current = o
		}
	}
	if d.Settings != nil {
		if g, ok := d.Settings.Group(theme.SettingsGroup(s.Theme)); ok {
			b, err := settingsGroupBody(ctx, d, siteID, g)
			if err != nil {
				return ThemeState{}, err
			}
			st.Settings = &b
		}
	}
	if s.Test != nil {
		st.Test = themeTestOut(*s.Test, all)
		for _, arm := range s.Test.Arms {
			if d.Settings == nil {
				break
			}
			if g, ok := d.Settings.Group(theme.SettingsGroup(arm.Theme)); ok {
				b, err := settingsGroupBody(ctx, d, siteID, g)
				if err != nil {
					return ThemeState{}, err
				}
				st.TestSettings = append(st.TestSettings, b)
			}
		}
	}
	return st, nil
}

// unavailableIn are the theme block types a site on theme to cannot use: those of every compiled theme that the
// collection does not offer with to, by type, with the theme that declares them.
func (d Deps) unavailableIn(def module.CollectionDef, to string) map[string]ManifestUnavailableBlock {
	out := map[string]ManifestUnavailableBlock{}
	if def.Blocks == nil {
		return out
	}
	have := def.Blocks(to)
	all := d.themeManifests()
	for _, id := range slices.Sorted(maps.Keys(all)) {
		if id == to {
			continue
		}
		for typ, b := range def.Blocks(id) {
			if _, ok := have[typ]; ok {
				continue
			}
			if _, seen := out[typ]; !seen {
				out[typ] = ManifestUnavailableBlock{Theme: id, ThemeName: cmp.Or(all[id].Name, id), Label: cmp.Or(b.Label, typ)}
			}
		}
	}
	return out
}

// blocksOf are the labels of the blocks in the stored list whose type is in types, each once, in page order.
func blocksOf(raw json.RawMessage, types map[string]ManifestUnavailableBlock) []string {
	var bs []struct {
		Type string `json:"type"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &bs) != nil {
		return nil
	}
	var out []string
	for _, b := range bs {
		if u, ok := types[b.Type]; ok && !slices.Contains(out, u.Label) {
			out = append(out, u.Label)
		}
	}
	return out
}

// shownBy reports whether the warning at pointer is a schema error inside a value the theme of view (a collection as
// manifestCollection gives it for that theme) shows: an entry field it uses, or a block it renders, outside its data
// properties it does not use; a block's text for a theme ("/blocks/<i>/themes/<theme>/<field>") only when that theme
// is view's. The "not shown" notes of whole blocks (pointer "/blocks/<i>") are not schema errors.
func shownBy(view ManifestCollection, blocksJSON json.RawMessage, pointer string) bool {
	tok := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
	for i := range tok {
		tok[i] = strings.NewReplacer("~1", "/", "~0", "~").Replace(tok[i])
	}
	used := func(schema json.RawMessage, name string) bool {
		var s struct {
			Properties map[string]map[string]any `json:"properties"`
		}
		if json.Unmarshal(schema, &s) != nil {
			return true
		}
		return s.Properties[name][module.UnusedMark] != true
	}
	switch {
	case len(tok) >= 2 && tok[0] == "fields":
		return used(view.Fields, tok[1])
	case len(tok) >= 3 && tok[0] == "blocks":
		at, err := strconv.Atoi(tok[1])
		var bs []struct {
			Type string `json:"type"`
		}
		if err != nil || json.Unmarshal(blocksJSON, &bs) != nil || at < 0 || at >= len(bs) {
			return false
		}
		b, ok := view.Blocks[bs[at].Type]
		if !ok {
			return false // not rendered by that theme either
		}
		if len(tok) > 3 && tok[2] == "themes" {
			return tok[3] == view.theme && (len(tok) < 5 || used(b.Schema, tok[4]))
		}
		return len(tok) < 4 || tok[2] != "data" || used(b.Schema, tok[3])
	}
	return false
}

// hiddenErrors names, each once, the fields and blocks of e with a schema error in a value the theme of view shows and
// the current one (cur) does not (shownBy). The errors are warnings while no theme of the site shows the value, issues
// once a tested one does; advice about a valid value is none.
func (c collCall) hiddenErrors(view, cur ManifestCollection, e module.Entry) []string {
	var out []string
	where := c.whereIn(e)
	for _, w := range slices.Concat(e.Issues, e.Warnings) {
		if w.Advice || !shownBy(view, e.Blocks, w.Pointer) || shownBy(cur, e.Blocks, w.Pointer) {
			continue
		}
		name := cmp.Or(where(w.Pointer), fieldLabel(c.def, nil, e.Fields, e.Blocks, w.Pointer))
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// impactRows gathers the affected language versions of one collection; its documents are counted once.
type impactRows struct {
	docs map[string]bool
	rows []ImpactPage
}

func (r *impactRows) add(c collCall, e module.Entry, doc string, items []string, liveOnly bool) {
	if len(items) == 0 {
		return
	}
	if r.docs == nil {
		r.docs = map[string]bool{}
	}
	r.docs[doc] = true
	r.rows = append(r.rows, ImpactPage{Type: c.def.Type, Doc: doc, Entry: e.ID, Locale: e.Locale, Title: entryTitle(c.def, e), Items: items, LiveOnly: liveOnly})
}

// into adds what was gathered to the answer: the rows by document (order: the documents' place in the lists), then
// language; only the number of documents when the caller may not view them.
func (r *impactRows) into(order map[string]int, view bool, count *int, pages *[]ImpactPage, restricted *int) {
	*count += len(r.docs)
	if !view {
		*restricted += len(r.docs)
		return
	}
	slices.SortStableFunc(r.rows, func(a, b ImpactPage) int { return cmp.Compare(order[a.Doc], order[b.Doc]) })
	*pages = append(*pages, r.rows...)
}

// themeImpact names and counts the documents of the site (of the modules on there) whose draft or live copy holds a
// theme block that theme to lacks or a module block it does not support, and those with hidden errors it would show;
// it lists the current theme's menu slots to does not declare.
func (d Deps) themeImpact(ctx context.Context, u auth.User, s site.Site, to theme.Manifest) (ThemeImpact, error) {
	out := ThemeImpact{LostMenuSlots: []string{}, BlockPages: []ImpactPage{}, HiddenErrorPages: []ImpactPage{}}
	if cur, ok := d.themeManifests()[s.Theme]; ok {
		for _, m := range cur.Menus {
			if !to.HasMenu(m.Slot) {
				out.LostMenuSlots = append(out.LostMenuSlots, m.Slot)
			}
		}
	}
	for _, def := range d.collections() {
		if on, err := d.moduleOn(ctx, s.ID, OwnedCollection, def.Type); err != nil {
			return ThemeImpact{}, err
		} else if !on {
			continue
		}
		c := collCall{ctx: ctx, d: d, def: def, user: u, site: s}
		types := d.unavailableIn(def, to.ID)
		view := manifestCollection(def, to.ID, to.Supports, nil) // what theme to offers and uses
		cur := manifestCollection(def, s.Theme, d.themeManifests()[s.Theme].Supports, nil)
		// The module block types theme to does not support stop showing too.
		for typ, b := range view.UnsupportedBlocks {
			types[typ] = ManifestUnavailableBlock{Label: b.Label}
		}
		var gone, hidden impactRows
		order := map[string]int{}
		for _, l := range s.Locales {
			rows, err := def.Impl.List(ctx, s.ID, l.Code)
			if err != nil {
				return ThemeImpact{}, err
			}
			for _, r := range rows {
				if _, seen := order[r.DocID]; !seen {
					order[r.DocID] = len(order)
				}
				if r.ID == "" {
					continue
				}
				e, err := def.Impl.Get(ctx, s.ID, r.ID)
				if errors.Is(err, module.ErrEntryNotFound) {
					continue // deleted meanwhile
				}
				if err != nil {
					return ThemeImpact{}, err
				}
				draft := blocksOf(e.Blocks, types)
				gone.add(c, e, r.DocID, draft, false)
				if e.Live != nil {
					live := slices.DeleteFunc(blocksOf(e.Live.Blocks, types), func(b string) bool { return slices.Contains(draft, b) })
					gone.add(c, e, r.DocID, live, true)
				}
				hidden.add(c, e, r.DocID, c.hiddenErrors(view, cur, e), false)
			}
		}
		mayView := c.canView()
		gone.into(order, mayView, &out.PagesWithUnavailableBlocks, &out.BlockPages, &out.BlockPagesRestricted)
		hidden.into(order, mayView, &out.PagesWithHiddenErrors, &out.HiddenErrorPages, &out.HiddenErrorPagesRestricted)
	}
	return out, nil
}

func registerThemeOps(api huma.API, d Deps) {
	access := Access{SitePerm: PermThemes, Token: TokenSettings}
	tags := []string{"theme"}

	Register(api, Access{SitePerm: PermThemes, Token: TokenAllowed}, huma.Operation{
		OperationID: "theme-get", Method: http.MethodGet, Path: "/sites/{site}/theme", Tags: tags,
		Summary: "The site's theme, the compiled themes (with the modules each needs that are off here) and the theme's settings",
	}, func(ctx context.Context, _ *siteParam) (*themeStateOut, error) {
		st, _ := SiteFrom(ctx)
		out, err := d.themeState(ctx, st.ID)
		if err != nil {
			return nil, fail(ctx, "theme", err)
		}
		return &themeStateOut{Body: out}, nil
	})

	Register(api, access, huma.Operation{
		OperationID: "theme-impact", Method: http.MethodGet, Path: "/sites/{site}/theme/impact", Tags: tags,
		Summary: "What switching the site to another theme changes: pages with blocks the theme lacks, menu slots that go",
	}, func(ctx context.Context, in *themeImpactIn) (*themeImpactOut, error) {
		st, _ := SiteFrom(ctx)
		to, ok := d.themeManifests()[in.To]
		if !ok {
			return nil, problem(http.StatusNotFound, "not_found", "no such theme")
		}
		u, _ := UserFrom(ctx)
		out, err := d.themeImpact(ctx, u, st, to)
		if err != nil {
			return nil, fail(ctx, "theme impact", err)
		}
		return &themeImpactOut{Body: out}, nil
	})

	Register(api, access, huma.Operation{
		OperationID: "theme-put", Method: http.MethodPut, Path: "/sites/{site}/theme", Tags: tags,
		Summary: "Switch the site to a compiled theme at once; the modules listed are switched on first, which needs " +
			"modules.manage too (403) and only the theme's required modules that are off (422 modules_not_needed). Refused " +
			"(422 modules_off) while the theme needs a module that is off and not listed, and (409 test_running) while a " +
			"theme test runs. Content keeps the old theme's blocks",
	}, func(ctx context.Context, in *putThemeIn) (*themeStateOut, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		if d.SwitchTheme == nil {
			return nil, problem(http.StatusNotFound, "not_found", "no such theme")
		}
		if err := d.mayEnableModules(ctx, u, st.ID, in.Body.EnableModules); err != nil {
			return nil, err
		}
		switch err := d.SwitchTheme(ctx, st.ID, in.Body.Theme, in.Body.EnableModules, u.ID); {
		case errors.Is(err, site.ErrUnknownTheme):
			return nil, problem(http.StatusUnprocessableEntity, "invalid_theme", "the theme cannot be used",
				fieldErr("/theme", "no such theme"))
		case errors.Is(err, site.ErrTestRunning):
			return nil, testRunningProblem()
		case err != nil:
			return nil, moduleRefusal(ctx, "switch theme", err)
		}
		out, err := d.themeState(ctx, st.ID)
		if err != nil {
			return nil, fail(ctx, "theme", err)
		}
		return &themeStateOut{Body: out}, nil
	})
}

// mayEnableModules refuses switching modules on to a caller without modules.manage: themes.manage alone switches only
// themes.
func (d Deps) mayEnableModules(ctx context.Context, u auth.User, siteID int64, enable []string) error {
	if len(enable) == 0 {
		return nil
	}
	can, err := userCan(ctx, d, u, siteID, PermModules)
	if err != nil {
		return fail(ctx, "can", err)
	}
	if !can {
		return problem(http.StatusForbidden, "forbidden", "switching modules on needs the right to manage modules")
	}
	return nil
}

// moduleRefusal answers a refusal of the modules a theme needs; any other err is a failure of what.
func moduleRefusal(ctx context.Context, what string, err error) error {
	var off *ModulesOffError
	var stray *NotNeededError
	switch {
	case errors.As(err, &stray):
		return problem(http.StatusUnprocessableEntity, "modules_not_needed", stray.Error(),
			modulesOffInfo{stray.Modules}, fieldErr("/enableModules", stray.Error()))
	case errors.As(err, &off):
		return problem(http.StatusUnprocessableEntity, "modules_off", off.Error(), modulesOffInfo{off.Modules})
	}
	return fail(ctx, what, err)
}
