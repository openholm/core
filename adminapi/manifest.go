package adminapi

import (
	"cmp"
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"sort"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
	"openholm.com/core/media"
	"openholm.com/core/menus"
	"openholm.com/core/module"
	"openholm.com/core/settings"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// Areas of the admin: the main one (content, media and messages), the site's settings and the installation's (workspace).
const (
	AreaMain      = "main"
	AreaSite      = "site"
	AreaWorkspace = "workspace"
)

// Section is a group of the admin menu in an area. The core owns the set; modules add items to it.
type Section struct {
	ID, Label, Area string
	Order           int
}

var coreSections = []Section{
	{module.SectionContent, "Content", AreaMain, 10},
	{module.SectionMedia, "Media", AreaMain, 15},
	{module.SectionMessages, "Inbox", AreaMain, 20},
	{module.SectionSiteGeneral, "General", AreaSite, 30},
	{module.SectionSiteLook, "Look", AreaSite, 40},
	{module.SectionSiteSearch, "Search", AreaSite, 50},
	{module.SectionSiteAccess, "Access", AreaSite, 60},
	{module.SectionWorkspace, "Workspace", AreaWorkspace, 90},
}

// coreMenu are the items the core itself declares: Media in its own section; Languages and Domain next to the General
// and Contact groups (settingsItems) in site.general; Theme, Menus and Modules in site.look; People in site.access; the
// workspace: Sites, Roles, API tokens (everybody) and Background jobs (owners). Sites lists the sites the person may
// open, so everybody sees it; creating one is for owners.
var coreMenu = []module.MenuItem{
	{Section: module.SectionMedia, ID: "media", Label: "Media", Route: "/media", Order: 50},
	{Section: module.SectionSiteLook, ID: "menus", Label: "Menus", Route: "/menus", Perm: menus.PermEdit, Order: 15},
	{Section: module.SectionSiteGeneral, ID: "languages", Label: "Languages", Route: "/settings/languages", Perm: settings.PermSettings, Order: 30},
	{Section: module.SectionSiteGeneral, ID: "domain", Label: "Domain", Route: "/settings/domain", Owner: true, Order: 40},
	{Section: module.SectionSiteLook, ID: "theme", Label: "Theme", Route: "/settings/theme", Perm: PermThemes, Order: 10},
	{Section: module.SectionSiteLook, ID: "texts", Label: "Theme texts", Route: "/settings/texts", Perm: PermThemes, Order: 12},
	{Section: module.SectionSiteLook, ID: "modules", Label: "Modules", Route: "/settings/modules", Perm: PermModules, Order: 20},
	{Section: module.SectionSiteAccess, ID: "people", Label: "People", Route: "/settings/people", Perm: "users.manage", Order: 10},
	{Section: module.SectionWorkspace, ID: "sites", Label: "Sites", Route: "/settings/sites", Order: 10},
	{Section: module.SectionWorkspace, ID: "roles", Label: "Roles", Route: "/settings/roles", Owner: true, Order: 20},
	{Section: module.SectionWorkspace, ID: "tokens", Label: "API tokens", Route: "/settings/tokens", Order: 30},
	{Section: module.SectionWorkspace, ID: "jobs", Label: "Background jobs", Route: "/settings/jobs", Owner: true, Order: 40},
}

// trashItem is the documents trash in Content: the manifest lists it only while the trash holds a row the person sees.
var trashItem = module.MenuItem{Section: module.SectionContent, ID: "trash", Label: "Trash", Route: "/trash", Order: 95, Group: module.GroupFooter}

// scheduledItem is the Scheduled screen in Content, next to Trash: the manifest lists it only while the site has a
// schedule the person sees (of a type they may publish).
var scheduledItem = module.MenuItem{Section: module.SectionContent, ID: "scheduled", Label: "Scheduled", Route: "/scheduled", Order: 94, Group: module.GroupWorkflow}

// setBadge puts b on the core item id when n is above 0.
func setBadge(sections []ManifestSection, id string, n int, b ManifestBadge) {
	if n <= 0 {
		return
	}
	for _, s := range sections {
		for i := range s.Items {
			if s.Items[i].ID == id {
				s.Items[i].Badge = &b
			}
		}
	}
}

// AreaOf returns the area of a section of the admin menu; false when id is not a section.
func AreaOf(id string) (string, bool) {
	for _, s := range coreSections {
		if s.ID == id {
			return s.Area, true
		}
	}
	return "", false
}

// IsSection reports whether id is a section of the admin menu.
func IsSection(id string) bool {
	_, ok := AreaOf(id)
	return ok
}

// IsGroup reports whether group is a group of the section's panel: only the content section has groups.
func IsGroup(section, group string) bool {
	return section == module.SectionContent && (group == module.GroupTypes || group == module.GroupWorkflow || group == module.GroupFooter)
}

// menuGroup is the group an item shows in: its own, or types for a content item that names none or names a group not
// in groups (the declared groups that are on).
func menuGroup(it module.MenuItem, groups []module.PanelGroup) string {
	if it.Section != module.SectionContent || IsGroup(it.Section, it.Group) ||
		slices.ContainsFunc(groups, func(g module.PanelGroup) bool { return g.ID == it.Group }) {
		return it.Group
	}
	return module.GroupTypes
}

// ManifestSite is the site the manifest is for.
type ManifestSite struct {
	ID              int64    `json:"id"`
	Name            string   `json:"name"`
	DefaultLocale   string   `json:"defaultLocale"`
	Hosts           []string `json:"hosts" nullable:"false"`
	TimeZone        string   `json:"timeZone" doc:"The site time zone (setting general.timeZone, an IANA name); UTC when unset"`
	EditorListItems int      `json:"editorListItems" doc:"How many list items the editor shows under a closed block card (setting general.editorListItems); 0: all, 5 when unset"`
	URLMode         string   `json:"urlMode" enum:"unprefixed,prefixed" doc:"Whether every language has a prefix in addresses (prefixed) or only the other languages (unprefixed)"`
	EditLocales     []string `json:"editLocales" nullable:"false" doc:"The languages this user may change on the site; empty: all of them (an owner always)"`
	ReadyNotice     bool     `json:"readyNotice" doc:"At least one channel (mail or the site's Telegram chat) can deliver a ready-to-publish notice"`
	// Themes are testedThemes with their names.
	Themes []ManifestTheme `json:"themes" nullable:"false" doc:"The current theme first, then those of a theme test the build holds"`
}

// ManifestTheme names a compiled theme.
type ManifestTheme struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ManifestItem is a menu entry.
type ManifestItem struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Route string `json:"route"`
	// Group places the item in a group of its section's panel.
	Group string         `json:"group,omitempty" doc:"The group of the section's panel the item shows in (content only: types, workflow, footer or one of the section's groups); absent in the other sections"`
	Icon  string         `json:"icon,omitempty" enum:"file,newspaper,package,folder-tree,tag,user,box" doc:"The item's panel icon; absent: the group's own"`
	Badge *ManifestBadge `json:"badge,omitempty" doc:"A count that needs attention; absent when there is none"`
	// Screen names the screen of the module's admin extension drawn at Route.
	Screen string `json:"screen,omitempty" doc:"A screen of the module's admin extension drawn at the route; absent: a core screen"`
}

// ManifestBadge is a count shown on a menu item (Media: files missing alt text); its own route opens the item's screen
// filtered to what it counts.
type ManifestBadge struct {
	Count int    `json:"count"`
	Label string `json:"label" doc:"A string key of the admin's dictionary; the text itself when it has none"`
	Route string `json:"route"`
}

// ModuleBadge is the count of a module's menu item Section/Item: shown when Count gives more than 0, with Label and
// the route Count gives (the item's own when "").
type ModuleBadge struct {
	Section, Item, Label string
	Count                func(ctx context.Context, siteID, userID int64) (int, string)
}

// ManifestSection is a menu group with the items the user may see.
type ManifestSection struct {
	ID    string         `json:"id"`
	Label string         `json:"label"`
	Area  string         `json:"area" enum:"main,site,workspace" doc:"Where the admin shows the section: main (content), site (the site's settings) or workspace"`
	Items []ManifestItem `json:"items" nullable:"false"`
	// Groups are the module groups of the section's panel, in the order the admin shows them.
	Groups []ManifestGroup `json:"groups,omitempty" doc:"The groups modules declared for the section's panel that hold an item listed here, in panel order (between types and workflow); absent when there is none. Content only; types, workflow and footer are never listed"`
}

// ManifestGroup is a group of the Content panel a module declared.
type ManifestGroup struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// ManifestBlock describes a block type of a collection.
type ManifestBlock struct {
	Label  string          `json:"label"`
	Schema json.RawMessage `json:"schema" doc:"JSON Schema of the block's data"`
	Icon   string          `json:"icon,omitempty" enum:"pilcrow,heading,list,quote,code,minus,image,images,video,panel-top,square,layout-grid,chart-column,clock,info,mouse-pointer-click,list-ordered,text-cursor-input,download,puzzle,key-round,newspaper,star,link,list-checks,terminal,table,circle-help,rows-3,building,monitor,tag,footprints,sparkles,briefcase,box" doc:"The block's icon on its card and in the slash menu; absent: the generic one"`
	Group  string          `json:"group,omitempty" enum:"text,media,sections" doc:"The slash menu group; absent: sections"`
	Kind   string          `json:"kind,omitempty" enum:"global" doc:"global: the block places a global block (data {doc}); not in the slash menu's Blocks list. Absent: an ordinary block"`
	// OnlyIn is set while the site has a theme test and only some of its themes show the block.
	OnlyIn []string `json:"onlyIn,omitempty" doc:"The tested themes that show it, when not all do"`
	// UnusedBy is set while the site has a theme test: the text fields a tested theme would not show, so the form
	// offers it no text of its own for them.
	UnusedBy map[string][]string `json:"unusedBy,omitempty" doc:"Theme id to the block's text fields it does not use, during a theme test"`
	// ThemeOwn: a theme's own block type, which takes no texts for single themes.
	ThemeOwn bool `json:"themeOwn,omitempty" doc:"A block type the site's theme declares; it takes no text for a theme"`
}

// ManifestPerms says what the user may do with a collection on the site.
type ManifestPerms struct {
	Create  bool `json:"create"`
	Edit    bool `json:"edit"`
	EditOwn bool `json:"editOwn"`
	Publish bool `json:"publish"`
	Delete  bool `json:"delete"`
}

// ManifestCollection is an editable type the user may open.
type ManifestCollection struct {
	theme      string                   // the theme the collection is told for (manifestCollection)
	Label      string                   `json:"label"`
	Kind       string                   `json:"kind" doc:"A tag for the admin to pick a screen (\"taxonomy\"); empty for a generic type"`
	TitleField string                   `json:"titleField"`
	FixedSlugs []string                 `json:"fixedSlugs" nullable:"false"`
	Fields     json.RawMessage          `json:"fields" doc:"JSON Schema of an entry's fields"`
	Blocks     map[string]ManifestBlock `json:"blocks" nullable:"false"`
	// DescriptionField names the meta description field the SEO section edits; empty when the type does not say.
	DescriptionField string `json:"descriptionField" doc:"The field holding the meta description (\"summary\"); empty: \"description\" when the schema has a string one"`
	// UnavailableBlocks lets the editor show a block of a theme the site no longer uses as a locked card.
	UnavailableBlocks map[string]ManifestUnavailableBlock `json:"unavailableBlocks" nullable:"false" doc:"Block types of the other compiled themes, by type; kept in content, not rendered on this site"`
	// UnsupportedBlocks lets the editor show a module block the site's theme does not render as a locked card.
	UnsupportedBlocks map[string]ManifestUnsupportedBlock `json:"unsupportedBlocks" nullable:"false" doc:"Module block types the site's theme does not render (theme.json supports), by type; kept in content, not offered, not rendered"`
	// Starters are the active theme's page starters for this content type.
	Starters []ManifestStarter `json:"starters" nullable:"false" doc:"The site theme's page starters for this content type, by id"`
	// Patterns are the active theme's block patterns whose every block type the collection offers.
	Patterns []ManifestPattern `json:"patterns" nullable:"false" doc:"The site theme's block patterns this content type can hold, by id"`
	Perms    ManifestPerms     `json:"perms"`
	Labels   ManifestLabels    `json:"labels"`
	// ListFields are the field names the list shows beside the title, in order.
	ListFields []string `json:"listFields" nullable:"false" doc:"Top-level field names the list shows next to the title, in order; empty for none"`
	// Preview: the type renders a draft preview (CollectionDef.Preview); without one the editor offers no Split,
	// Preview or shared preview.
	Preview bool `json:"preview" doc:"The type has a draft preview; false: the editor offers no Split, Preview or preview link"`
	// HasBlocks: the type's entries have blocks (CollectionDef.Blocks is set); without them the editor shows no
	// block canvas and sends no blocks.
	HasBlocks bool `json:"hasBlocks" doc:"The entries have blocks; false: fields only, the editor shows no block canvas"`
	// AddressBase is the path a new entry's address starts with, within its language.
	AddressBase string `json:"addressBase" doc:"The path of a new entry within its language up to its slug (\"/blog/\", \"/\" for pages); empty when the entries have no address"`
}

// ManifestStarter is a page starter the editor offers on an empty page.
type ManifestStarter struct {
	ID     string          `json:"id"`
	Label  string          `json:"label" doc:"A string key of the admin's dictionary; the text itself when it has none"`
	Blocks json.RawMessage `json:"blocks" doc:"The starter's blocks, [{type, data}], without ids"`
}

// ManifestPattern is a block pattern the editor inserts, as a copy, at the cursor.
type ManifestPattern struct {
	ID          string          `json:"id"`
	Label       string          `json:"label" doc:"A string key of the admin's dictionary; the text itself when it has none"`
	Description string          `json:"description" doc:"The menu's sub line, a string key or the text; empty: the admin sums up the blocks"`
	Blocks      json.RawMessage `json:"blocks" doc:"The pattern's blocks, [{type, data}], without ids"`
}

// ManifestUnavailableBlock is a block type of a compiled theme other than the site's.
type ManifestUnavailableBlock struct {
	Theme     string `json:"theme" doc:"The theme's id"`
	ThemeName string `json:"themeName" doc:"The theme's name, for \"Block from theme {theme}\""`
	Label     string `json:"label" doc:"The block type's label"`
}

// ManifestUnsupportedBlock is a module block type the site's theme does not render (theme.json supports).
type ManifestUnsupportedBlock struct {
	Label string `json:"label" doc:"The block type's label"`
}

// ManifestLabels are string keys (see Manifest.Strings) naming a collection on the generic screens;
// an empty key means the admin's generic text.
type ManifestLabels struct {
	Singular  string `json:"singular"`
	Plural    string `json:"plural"`
	New       string `json:"new"`
	Empty     string `json:"empty"`
	EmptyBody string `json:"emptyBody"`
}

// ManifestMenuSlot is a menu slot of the site's theme.
type ManifestMenuSlot struct {
	Slot  string `json:"slot"`
	Label string `json:"label"`
}

// Manifest is what the admin renders its generic screens from.
type Manifest struct {
	Site      ManifestSite       `json:"site"`
	MenuSlots []ManifestMenuSlot `json:"menuSlots" nullable:"false" doc:"Slots of the site.themes, the current's first"`
	// OrphanedMenus lets the Menus screen reach stored menus when the theme declares no slot at all.
	OrphanedMenus []string                      `json:"orphanedMenus" nullable:"false" doc:"Slots with stored items the theme does not declare; empty without menus.edit"`
	Permissions   []string                      `json:"permissions" nullable:"false" doc:"What the user may do on the site, in registration order"`
	Sections      []ManifestSection             `json:"sections" nullable:"false"`
	Collections   map[string]ManifestCollection `json:"collections" nullable:"false"`
	Strings       map[string]string             `json:"strings" nullable:"false" doc:"The modules' admin strings in the admin language, merged into its dictionary"`
	Brand         *ManifestBrand                `json:"brand,omitempty" doc:"What this site changes about the admin's look (logo, accent tokens); absent when it changes nothing"`
	Extensions    map[string]ManifestExtension  `json:"extensions" nullable:"false" doc:"The admin extensions of the modules on for the site, by module name"`
}

// ManifestExtension is a module's admin bundle: the entry the admin imports and the style sheets it needs.
type ManifestExtension struct {
	Entry string   `json:"entry" doc:"URL of the entry ES module"`
	CSS   []string `json:"css" nullable:"false" doc:"URLs of its style sheets, in order"`
}

type manifestResp struct{ Body Manifest }

// collections returns the registered collections; none when the API was built without them.
func (d Deps) collections() []module.CollectionDef {
	if d.Collections == nil {
		return nil
	}
	return d.Collections()
}

// menu returns the items the core declares and those of the modules on for the site.
func (d Deps) menu(ctx context.Context, siteID int64) ([]module.MenuItem, error) {
	items := append([]module.MenuItem{}, coreMenu...)
	if d.Menu == nil {
		return items, nil
	}
	for _, it := range d.Menu() {
		on, err := d.moduleOn(ctx, siteID, OwnedMenu, it.Section+"/"+it.ID)
		if err != nil {
			return nil, err
		}
		if on {
			items = append(items, it)
		}
	}
	return items, nil
}

// userCan is Authorizer.Can where an empty permission id grants nobody.
func userCan(ctx context.Context, d Deps, u auth.User, siteID int64, perm string) (bool, error) {
	if perm == "" {
		return false, nil
	}
	return d.Authz.Can(ctx, u, siteID, perm)
}

func registerManifestOps(api huma.API, d Deps) {
	Register(api, Access{SiteMember: true, Token: TokenAllowed}, huma.Operation{
		OperationID: "manifest-get", Method: http.MethodGet, Path: "/sites/{site}/manifest", Tags: []string{"manifest"},
		Summary: "What the admin shows this user on the site: menu, permissions, collections and their schemas",
	}, func(ctx context.Context, _ *siteParam) (*manifestResp, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)

		allowed := map[string]bool{}
		m := Manifest{Permissions: []string{}, Sections: []ManifestSection{}, Collections: map[string]ManifestCollection{},
			MenuSlots: []ManifestMenuSlot{}, OrphanedMenus: []string{}, Strings: map[string]string{},
			Extensions: map[string]ManifestExtension{}}
		if d.Strings != nil {
			maps.Copy(m.Strings, d.Strings())
		}
		if d.Extensions != nil {
			for name, ext := range d.Extensions() {
				on := true
				if d.ModuleOn != nil {
					var err error
					if on, err = d.ModuleOn(ctx, st.ID, name); err != nil {
						return nil, fail(ctx, "module switch", err)
					}
				}
				if on {
					m.Extensions[name] = ext
				}
			}
		}
		for _, s := range d.menuSlots(st) {
			m.MenuSlots = append(m.MenuSlots, ManifestMenuSlot{Slot: s.Slot, Label: s.Label})
		}
		for _, p := range d.perms() {
			ok, err := userCan(ctx, d, u, st.ID, p.ID)
			if err != nil {
				return nil, fail(ctx, "can", err)
			}
			if ok {
				allowed[p.ID] = true
				m.Permissions = append(m.Permissions, p.ID)
			}
		}

		if allowed[menus.PermEdit] && d.Menus != nil {
			stored, err := d.Menus.Slots(ctx, st.ID)
			if err != nil {
				return nil, fail(ctx, "menu slots", err)
			}
			for _, slot := range stored {
				if _, ok := declared(d.menuSlots(st), slot); !ok {
					m.OrphanedMenus = append(m.OrphanedMenus, slot)
				}
			}
		}
		hosts, err := d.Sites.Hosts(ctx, st.ID)
		if err != nil {
			return nil, fail(ctx, "site hosts", err)
		}
		m.Site = ManifestSite{ID: st.ID, Name: st.Name, DefaultLocale: st.DefaultLocale, Hosts: hosts, TimeZone: "UTC", URLMode: string(st.URLMode),
			EditLocales: []string{}, Themes: []ManifestTheme{}}
		all := d.themeManifests()
		for _, id := range d.testedThemes(st) {
			m.Site.Themes = append(m.Site.Themes, ManifestTheme{ID: id, Name: cmp.Or(all[id].Name, id)})
		}
		if !u.IsOwner {
			scope, err := d.Auth.SiteLocales(ctx, u.ID, st.ID)
			if err != nil {
				return nil, fail(ctx, "site locales", err)
			}
			m.Site.EditLocales = shownLocales(false, scope)
		}
		general, err := siteGeneral(ctx, d, st.ID)
		if err != nil {
			return nil, fail(ctx, "site settings", err)
		}
		if m.Brand, err = siteBrand(ctx, d, st); err != nil {
			return nil, fail(ctx, "site brand", err)
		}
		m.Site.TimeZone = theme.Location(general.TimeZone).String()
		m.Site.EditorListItems = general.listItems()
		m.Site.ReadyNotice = d.mailOn() || (d.telegramOn() && general.telegramChatID() != "")

		items, err := d.menu(ctx, st.ID)
		if err != nil {
			return nil, fail(ctx, "module switch", err)
		}
		groups, err := settingsItems(ctx, d, u, st.ID)
		if err != nil {
			return nil, fail(ctx, "can", err)
		}
		items = append(items, groups...)
		// Media is for those who may upload or manage files; a person with neither would only meet 403s.
		if !allowed[media.PermUpload] && !allowed[media.PermManage] {
			items = slices.DeleteFunc(items, func(it module.MenuItem) bool { return it.Section == module.SectionMedia && it.ID == "media" })
		}
		for _, def := range d.collections() {
			p := def.Perms
			if !allowed[p.Edit] && !allowed[p.EditOwn] {
				continue
			}
			if on, err := d.moduleOn(ctx, st.ID, OwnedCollection, def.Type); err != nil {
				return nil, fail(ctx, "module switch", err)
			} else if !on {
				continue
			}
			m.Collections[def.Type] = d.siteCollection(def, d.testedThemes(st), allowed)
			route := def.Route
			if route == "" {
				route = "/c/" + def.Type
			}
			items = append(items, module.MenuItem{Section: def.Section, ID: def.Type, Label: def.Label, Route: route, Order: def.Order, Group: def.Group, Icon: def.Icon})
		}
		// Trash is there while it holds a row the person sees (the types they may delete), with the count of rows.
		trashRows := d.trashCount(ctx, u, st)
		if trashRows > 0 {
			items = append(items, trashItem)
		}
		// Scheduled is there while the site has a schedule the person sees, with the count of failed runs.
		scheduled, failed := d.scheduleCount(ctx, u, st)
		if scheduled > 0 {
			items = append(items, scheduledItem)
		}
		// A group is there while the module that declared it is on; the items naming it then show in types.
		var panel []module.PanelGroup
		if d.PanelGroups != nil {
			for _, g := range d.PanelGroups() {
				if on, err := d.moduleOn(ctx, st.ID, OwnedGroup, g.ID); err != nil {
					return nil, fail(ctx, "module switch", err)
				} else if on {
					panel = append(panel, g)
				}
			}
		}
		m.Sections = menuFor(items, panel, allowed, u)
		setBadge(m.Sections, trashItem.ID, trashRows, ManifestBadge{Count: trashRows, Label: "trash.count", Route: trashItem.Route})
		setBadge(m.Sections, scheduledItem.ID, failed, ManifestBadge{Count: failed, Label: "scheduled.failed", Route: scheduledItem.Route})
		d.addBadges(ctx, st.ID, m.Sections)
		d.addModuleBadges(ctx, st.ID, u.ID, m.Sections)
		return &manifestResp{Body: m}, nil
	})
}

// testedThemes are s.Themes without those of the test that the build lacks: they show nothing. The first stays.
func (d Deps) testedThemes(s site.Site) []string {
	all := d.themeManifests()
	themes := s.Themes()
	out := themes[:1:1]
	for _, id := range themes[1:] {
		if _, ok := all[id]; ok {
			out = append(out, id)
		}
	}
	return out
}

// siteCollection is def for the admin on a site prepared for themes (the current one first, at least one): a block
// type is offered when any of them shows it, a field or block property is marked unused when none that could show it
// uses it. Starters and patterns are the current theme's. With one theme it is that theme's manifestCollection.
func (d Deps) siteCollection(def module.CollectionDef, themes []string, allowed map[string]bool) ManifestCollection {
	all := d.themeManifests()
	views := make([]ManifestCollection, len(themes))
	for i, id := range themes {
		views[i] = manifestCollection(def, id, all[id].Supports, allowed)
	}
	c := views[0]
	c.UnavailableBlocks = d.unavailableIn(def, themes[0])
	c.Starters = d.startersFor(themes[0], def.Type)
	c.Patterns = d.patternsFor(themes[0], c.Blocks)
	if len(themes) == 1 {
		return c
	}
	var fields []string
	for i, id := range themes {
		unused := module.UnusedTypeFields(all[id].Supports, def.Type, def.Fields, def.TitleField)
		if i == 0 {
			fields = unused
		} else {
			fields = both(fields, unused)
		}
	}
	if len(def.Fields) > 0 {
		c.Fields = module.MarkUnused(def.Fields, fields)
	}
	if def.Blocks == nil {
		return c
	}

	blocks, unsupported := map[string]ManifestBlock{}, map[string]ManifestUnsupportedBlock{}
	shownIn, unused := map[string][]string{}, map[string][]string{}
	for i, id := range themes {
		schemas := def.Blocks(id)
		for typ := range schemas {
			delete(c.UnavailableBlocks, typ)
		}
		maps.Copy(unsupported, views[i].UnsupportedBlocks)
		for typ, b := range views[i].Blocks {
			// The theme's own blocks have no supports list, so this marks nothing on them.
			names := module.UnusedBlockFields(all[id].Supports, typ, schemas[typ].Schema)
			if _, seen := blocks[typ]; seen {
				names = both(unused[typ], names)
			} else {
				if len(schemas[typ].Schema) > 0 {
					b.Schema = schemas[typ].Schema
				}
				blocks[typ] = b
			}
			unused[typ] = names
			shownIn[typ] = append(shownIn[typ], cmp.Or(all[id].Name, id))
		}
	}
	for typ, b := range blocks {
		if !b.ThemeOwn {
			b.UnusedBy = unusedTexts(all, themes, views, typ, b.Schema)
		}
		b.Schema = module.MarkUnused(b.Schema, unused[typ])
		if len(shownIn[typ]) < len(themes) {
			b.OnlyIn = shownIn[typ]
		}
		blocks[typ] = b
		delete(unsupported, typ)
	}
	c.Blocks, c.UnsupportedBlocks = blocks, unsupported
	return c
}

// unusedTexts names, per theme of themes, the text fields of block type typ it would not show: all of them when it
// does not render the type, else those its supports leave out. Nil when every theme shows every one.
func unusedTexts(all map[string]theme.Manifest, themes []string, views []ManifestCollection, typ string,
	schema json.RawMessage) map[string][]string {
	texts := textFields(schema)
	out := map[string][]string{}
	for i, id := range themes {
		names := texts
		if _, shown := views[i].Blocks[typ]; shown {
			names = both(texts, module.UnusedBlockFields(all[id].Supports, typ, schema))
		}
		if len(names) > 0 {
			out[id] = names
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// textFields are the top-level data properties of a block schema that take a text for a theme, sorted: the strings
// marked "x-openholm-text" or "x-openholm-theme-text".
func textFields(schema json.RawMessage) []string {
	var s struct {
		Properties map[string]struct {
			Type      any  `json:"type"`
			Text      bool `json:"x-openholm-text"`
			ThemeText bool `json:"x-openholm-theme-text"`
		} `json:"properties"`
	}
	if json.Unmarshal(schema, &s) != nil {
		return nil
	}
	var out []string
	for name, p := range s.Properties {
		if p.Type == "string" && (p.Text || p.ThemeText) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// both are the names of a that b holds too.
func both(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(n string) bool { return !slices.Contains(b, n) })
}

// patternsFor lists the patterns of the theme whose every block type is one of blocks (a collection's offered ones).
func (d Deps) patternsFor(themeID string, blocks map[string]ManifestBlock) []ManifestPattern {
	out := []ManifestPattern{}
	if d.Patterns == nil || len(blocks) == 0 {
		return out
	}
	for _, p := range d.Patterns(themeID) {
		var bs []struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(p.Blocks, &bs) != nil || len(bs) == 0 || !allOffered(bs, blocks) {
			continue
		}
		out = append(out, ManifestPattern{ID: p.ID, Label: p.Label, Description: p.Description, Blocks: p.Blocks})
	}
	return out
}

// allOffered reports whether every block of bs has a type of blocks.
func allOffered(bs []struct {
	Type string `json:"type"`
}, blocks map[string]ManifestBlock) bool {
	for _, b := range bs {
		if _, ok := blocks[b.Type]; !ok {
			return false
		}
	}
	return true
}

// startersFor lists the starters of the theme that apply to the content type typ.
func (d Deps) startersFor(themeID, typ string) []ManifestStarter {
	out := []ManifestStarter{}
	if d.Starters == nil {
		return out
	}
	for _, s := range d.Starters(themeID) {
		if s.Type == typ {
			out = append(out, ManifestStarter{ID: s.ID, Label: s.Label, Blocks: s.Blocks})
		}
	}
	return out
}

// addBadges sets the counts of the core's items: Media counts the files used without alt text. A count that cannot
// be read is left out: the menu matters more than its badge.
func (d Deps) addBadges(ctx context.Context, siteID int64, sections []ManifestSection) {
	if d.Media == nil {
		return
	}
	for _, s := range sections {
		for i := range s.Items {
			if s.Items[i].ID != "media" {
				continue
			}
			st, err := d.Media.Stats(ctx, siteID)
			if err != nil {
				slog.ErrorContext(ctx, "adminapi: manifest badge", "err", err)
				continue
			}
			if st.MissingAlt > 0 {
				s.Items[i].Badge = &ManifestBadge{Count: st.MissingAlt, Label: "media.lib.missingAlt", Route: "/media?missingAlt=1"}
			}
		}
	}
}

// addModuleBadges sets the counts of the module items in the menu: an item of a module that is off is not there,
// so its count is never asked.
func (d Deps) addModuleBadges(ctx context.Context, siteID, userID int64, sections []ManifestSection) {
	for _, b := range d.Badges {
		for _, s := range sections {
			if s.ID != b.Section {
				continue
			}
			for i := range s.Items {
				if s.Items[i].ID != b.Item {
					continue
				}
				n, route := b.Count(ctx, siteID, userID)
				if n <= 0 {
					continue
				}
				if route == "" {
					route = s.Items[i].Route
				}
				s.Items[i].Badge = &ManifestBadge{Count: n, Label: b.Label, Route: route}
			}
		}
	}
}

// settingsItems are the menu items of the settings groups u may edit on the site (of the modules on there), each in
// the section its group names and ordered by the group's Order.
func settingsItems(ctx context.Context, d Deps, u auth.User, siteID int64) ([]module.MenuItem, error) {
	if d.Settings == nil {
		return nil, nil
	}
	var out []module.MenuItem
	for _, g := range d.Settings.Groups() {
		if g.ID == theme.SettingsKey || theme.IsSettingsGroup(g.ID) {
			continue // a theme's settings are edited in the Theme section
		}
		ok, err := canEditSettings(ctx, d, u, siteID, g)
		if err == nil && ok {
			ok, err = d.moduleOn(ctx, siteID, OwnedSettings, g.ID)
		}
		if err != nil {
			return nil, err
		}
		if ok {
			// Already checked: no Perm, so menuFor keeps it.
			out = append(out, module.MenuItem{Section: g.Section, ID: "site." + g.ID, Label: g.Label,
				Route: "/settings/site/" + g.ID, Order: g.Order})
		}
	}
	return out, nil
}

// manifestCollection is def for the admin on a site with theme themeID: its block types are the modules' the theme supports
// (sup, its theme.json supports; nil: all) and the theme's own; the others of the modules go to UnsupportedBlocks. The
// fields and block data properties the theme does not use are marked module.UnusedMark.
func manifestCollection(def module.CollectionDef, themeID string, sup *theme.Supports, allowed map[string]bool) ManifestCollection {
	has := func(id string) bool { return id != "" && allowed[id] }
	c := ManifestCollection{
		theme: themeID,
		Label: def.Label, Kind: def.Kind, TitleField: def.TitleField, DescriptionField: def.DescriptionField, FixedSlugs: append([]string{}, def.FixedSlugs...),
		Fields: def.Fields, Blocks: map[string]ManifestBlock{}, UnavailableBlocks: map[string]ManifestUnavailableBlock{},
		UnsupportedBlocks: map[string]ManifestUnsupportedBlock{}, Starters: []ManifestStarter{}, Patterns: []ManifestPattern{},
		Perms: ManifestPerms{
			Create: has(def.Perms.Create), Edit: has(def.Perms.Edit), EditOwn: has(def.Perms.EditOwn),
			Publish: has(def.Perms.Publish), Delete: has(def.Perms.Delete),
		},
		Labels:     ManifestLabels(def.Labels),
		ListFields: append([]string{}, def.ListFields...),
		Preview:    def.Preview != nil, HasBlocks: def.Blocks != nil, AddressBase: addressBase(def),
	}
	if len(c.Fields) == 0 {
		c.Fields = json.RawMessage(`{}`)
	}
	c.Fields = module.MarkUnused(c.Fields, module.UnusedTypeFields(sup, def.Type, c.Fields, def.TitleField))
	if def.Blocks != nil {
		modBlocks := def.Blocks("") // the modules' block types: those of a site with no theme
		for name, b := range def.Blocks(themeID) {
			_, fromModule := modBlocks[name]
			if fromModule && b.Kind != module.BlockKindGlobal && !module.BlockSupported(sup, name) {
				c.UnsupportedBlocks[name] = ManifestUnsupportedBlock{Label: cmp.Or(b.Label, name)}
				continue
			}
			schema := b.Schema
			if len(schema) == 0 {
				schema = json.RawMessage(`{}`)
			}
			if fromModule {
				schema = module.MarkUnused(schema, module.UnusedBlockFields(sup, name, schema))
			}
			c.Blocks[name] = ManifestBlock{Label: b.Label, Schema: schema, Icon: b.Icon, Group: b.Group, Kind: b.Kind,
				ThemeOwn: !fromModule}
		}
	}
	return c
}

// menuFor groups the items the user may see by section; empty sections are left out. The content section lists the
// declared groups that hold one of them (by Order, then ID).
func menuFor(items []module.MenuItem, groups []module.PanelGroup, allowed map[string]bool, u auth.User) []ManifestSection {
	groups = slices.Clone(groups)
	slices.SortStableFunc(groups, func(a, b module.PanelGroup) int {
		return cmp.Or(cmp.Compare(a.Order, b.Order), cmp.Compare(a.ID, b.ID))
	})
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Order != items[j].Order {
			return items[i].Order < items[j].Order
		}
		return items[i].ID < items[j].ID
	})
	out := []ManifestSection{}
	secs := append([]Section{}, coreSections...)
	sort.SliceStable(secs, func(i, j int) bool { return secs[i].Order < secs[j].Order })
	for _, s := range secs {
		ms := ManifestSection{ID: s.ID, Label: s.Label, Area: s.Area, Items: []ManifestItem{}}
		var seen []module.MenuItem
		for _, it := range items {
			if it.Section != s.ID || (it.Owner && !u.IsOwner) || (it.Perm != "" && !allowed[it.Perm]) {
				continue
			}
			seen = append(seen, it)
		}
		for _, it := range seen {
			ms.Items = append(ms.Items, ManifestItem{ID: it.ID, Label: it.Label, Route: it.Route, Group: menuGroup(it, groups), Icon: it.Icon, Screen: it.Screen})
		}
		if s.ID == module.SectionContent {
			for _, g := range groups {
				if slices.ContainsFunc(seen, func(it module.MenuItem) bool { return it.Group == g.ID }) {
					ms.Groups = append(ms.Groups, ManifestGroup{ID: g.ID, Label: g.Label})
				}
			}
		}
		if len(ms.Items) > 0 {
			out = append(out, ms)
		}
	}
	return out
}
