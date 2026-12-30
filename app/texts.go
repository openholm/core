package app

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"openholm.com/core/adminapi"
	"openholm.com/core/events"
	"openholm.com/core/module"
	"openholm.com/core/rendercache"
	"openholm.com/core/site"
	"openholm.com/core/texts"
	"openholm.com/core/theme"
)

// maxStringLen is the longest override text (each form of a plural one), in characters.
const maxStringLen = 1000

// textCache keeps each site's overrides of public texts in memory, loaded on first use. drop forgets a site; a load
// that started before the drop is not kept, so a save that lands during a load is read again next time.
type textCache struct {
	load func(ctx context.Context, siteID int64) ([]texts.Row, error)

	mu    sync.Mutex
	sites map[int64]theme.Strings
	gen   map[int64]uint64
	epoch uint64 // bumped by dropAll
}

func newTextCache(load func(ctx context.Context, siteID int64) ([]texts.Row, error)) *textCache {
	return &textCache{load: load, sites: map[int64]theme.Strings{}, gen: map[int64]uint64{}}
}

func (c *textCache) get(ctx context.Context, siteID int64) (theme.Strings, error) {
	c.mu.Lock()
	if s, ok := c.sites[siteID]; ok {
		c.mu.Unlock()
		return s, nil
	}
	gen, epoch := c.gen[siteID], c.epoch
	c.mu.Unlock()
	rows, err := c.load(ctx, siteID)
	if err != nil {
		return nil, err
	}
	over := theme.Strings{}
	for _, r := range rows {
		m, err := theme.ParseMessage(r.Value)
		if err != nil {
			slog.WarnContext(ctx, "stored text override skipped", "site", siteID, "locale", r.Locale, "key", r.Key, "err", err)
			continue
		}
		if over[r.Locale] == nil {
			over[r.Locale] = map[string]theme.Message{}
		}
		over[r.Locale][r.Key] = m
	}
	c.mu.Lock()
	if c.gen[siteID] == gen && c.epoch == epoch {
		c.sites[siteID] = over
	}
	c.mu.Unlock()
	return over, nil
}

func (c *textCache) drop(siteID int64) {
	c.mu.Lock()
	delete(c.sites, siteID)
	c.gen[siteID]++
	c.mu.Unlock()
}

// dropAll forgets every site, as drop does one.
func (c *textCache) dropAll() {
	c.mu.Lock()
	c.sites = map[int64]theme.Strings{}
	c.epoch++
	c.mu.Unlock()
}

// overrides are the site's overrides of public texts. A failed read is logged and keeps the render out of the cache;
// the page then shows the theme's and modules' texts.
func (a *App) overrides(ctx context.Context, siteID int64) theme.Strings {
	over, err := a.textCache.get(ctx, siteID)
	if err != nil {
		slog.ErrorContext(ctx, "read text overrides", "site", siteID, "err", err)
		rendercache.NoStore(ctx)
		return nil
	}
	return over
}

// subscribeTexts drops a site's overrides and its rendered pages when they change, in every copy.
func (a *App) subscribeTexts() {
	a.events.SubscribeEverywhere(events.StringsChanged, cachePriority, func(_ context.Context, e events.Event) {
		a.textCache.drop(e.SiteID)
		a.dropSite(e.SiteID)
	})
}

// keyInfo says who ships a key: "theme", "module" (with the module), "core" or "unused".
type keyInfo struct{ source, module string }

// siteThemes are the themes of s.Themes in their order, the current one first; nil for one the build lacks.
func (a *App) siteThemes(s site.Site) []*theme.Theme {
	all := a.themes()
	var out []*theme.Theme
	for _, id := range s.Themes() {
		out = append(out, all[id])
	}
	return out
}

// knownKeys are the keys of the site's themes (siteThemes), of its modules that are on and of the core. A key a module
// or the core ships too is theirs, unless the current theme ships it.
func (a *App) knownKeys(ctx context.Context, siteID int64, ths []*theme.Theme) (map[string]keyInfo, error) {
	known := map[string]keyInfo{}
	for _, k := range ths[0].Keys() {
		known[k] = keyInfo{source: "theme"}
	}
	on := map[string]bool{}
	for _, table := range a.publicStrings {
		for k := range table {
			if _, ok := known[k]; ok {
				continue
			}
			if a.coreKeys[k] {
				known[k] = keyInfo{source: "core"}
				continue
			}
			mod, _, _ := strings.Cut(k, ".")
			isOn, seen := on[mod]
			if !seen {
				if a.built[mod] {
					v, err := a.moduleOn(ctx, siteID, mod)
					if err != nil {
						return nil, err
					}
					isOn = v
				}
				on[mod] = isOn
			}
			if isOn {
				known[k] = keyInfo{source: "module", module: mod}
			}
		}
	}
	for _, th := range ths[1:] {
		for _, k := range th.Keys() {
			if _, ok := known[k]; !ok {
				known[k] = keyInfo{source: "theme"}
			}
		}
	}
	return known, nil
}

// siteLocales are the site's language codes, the default first.
func siteLocales(s site.Site) []string {
	out := []string{s.DefaultLocale}
	for _, l := range s.Locales {
		if l.Code != s.DefaultLocale {
			out = append(out, l.Code)
		}
	}
	return out
}

// shipped is the message of key in locale from the current theme, else a module or the core; no language fallback.
// Another theme of the site answers only for a key none of those has in any language: its translation of one they
// have is not what visitors of the current theme see.
func (a *App) shipped(ths []*theme.Theme, locale, key string) (theme.Message, bool) {
	if m, ok := ths[0].Message(locale, key); ok {
		return m, true
	}
	if m, ok := a.publicStrings[locale][key]; ok {
		return m, true
	}
	if len(ths) == 1 || a.ownKey(ths[0], key) {
		return theme.Message{}, false
	}
	for _, th := range ths[1:] {
		if m, ok := th.Message(locale, key); ok {
			return m, true
		}
	}
	return theme.Message{}, false
}

// ownKey reports whether the theme th, a module or the core ships key in some language.
func (a *App) ownKey(th *theme.Theme, key string) bool {
	for _, loc := range th.Locales() {
		if _, ok := th.Message(loc, key); ok {
			return true
		}
	}
	for _, table := range a.publicStrings {
		if _, ok := table[key]; ok {
			return true
		}
	}
	return false
}

// pluralKey reports whether key has plural forms in any language: as the current theme, a module or the core ship it,
// and for a key none of them has, as the first other theme of the site that does.
func (a *App) pluralKey(ths []*theme.Theme, key string) bool {
	// of reports whether th ships key, and with plural forms in some language.
	of := func(th *theme.Theme) (has, plural bool) {
		for _, loc := range th.Locales() {
			if m, ok := th.Message(loc, key); ok {
				has, plural = true, plural || m.Plural()
			}
		}
		return has, plural
	}
	has, plural := of(ths[0])
	for _, table := range a.publicStrings {
		if m, ok := table[key]; ok {
			has, plural = true, plural || m.Plural()
		}
	}
	for _, th := range ths[1:] {
		if has {
			break
		}
		has, plural = of(th)
	}
	return plural
}

// stringsTable is the admin's table of the site's public texts.
func (a *App) stringsTable(ctx context.Context, siteID int64) (adminapi.StringsOut, error) {
	s, err := a.sites.ByID(ctx, siteID)
	if err != nil {
		return adminapi.StringsOut{}, err
	}
	ths := a.siteThemes(s)
	known, err := a.knownKeys(ctx, siteID, ths)
	if err != nil {
		return adminapi.StringsOut{}, err
	}
	rows, err := a.texts.List(ctx, siteID)
	if err != nil {
		return adminapi.StringsOut{}, err
	}
	locales := siteLocales(s)
	overs := map[string]map[string]texts.Row{}
	for _, r := range rows {
		if !slices.Contains(locales, r.Locale) {
			continue // a language the site removed: kept, not shown
		}
		if _, ok := known[r.Key]; !ok {
			known[r.Key] = keyInfo{source: "unused"}
		}
		if overs[r.Key] == nil {
			overs[r.Key] = map[string]texts.Row{}
		}
		overs[r.Key][r.Locale] = r
	}
	out := adminapi.StringsOut{Theme: s.Theme, Locales: locales, Keys: make([]adminapi.StringKeyOut, 0, len(known))}
	if th := ths[0]; th != nil {
		out.Theme = cmp.Or(th.Manifest.Name, s.Theme)
	}
	for key, info := range known {
		k := adminapi.StringKeyOut{Key: key, Source: info.source, Module: info.module, Langs: map[string]adminapi.StringLangOut{}}
		if info.source == "unused" {
			for _, r := range overs[key] {
				if m, err := theme.ParseMessage(r.Value); err == nil && m.Plural() {
					k.Plural = true
				}
			}
		} else {
			k.Plural = a.pluralKey(ths, key)
		}
		for _, loc := range locales {
			var l adminapi.StringLangOut
			if info.source != "unused" {
				_, has := a.shipped(ths, loc, key)
				l.Missing = !has
				for _, from := range []string{loc, s.DefaultLocale} {
					// In the default language the site's own text comes first, as on the page.
					if r, ok := overs[key][from]; ok && from != loc {
						l.Default, l.From = r.Value, from
						break
					}
					if m, ok := a.shipped(ths, from, key); ok {
						l.Default, _ = json.Marshal(m)
						if from != loc {
							l.From = from
						}
						break
					}
				}
			}
			if r, ok := overs[key][loc]; ok {
				l.Override = r.Value
				l.UpdatedAt = r.UpdatedAt.UTC().Format(texts.TimeLayout)
			}
			k.Langs[loc] = l
		}
		out.Keys = append(out.Keys, k)
	}
	rank := map[string]int{"theme": 0, "module": 1, "core": 2, "unused": 3}
	slices.SortFunc(out.Keys, func(x, y adminapi.StringKeyOut) int {
		return cmp.Or(cmp.Compare(rank[x.Source], rank[y.Source]), cmp.Compare(x.Module, y.Module), cmp.Compare(x.Key, y.Key))
	})
	return out, nil
}

// putStrings saves the overrides in, all or none: an entry is refused for a language the site lacks, a key nobody
// ships (one only an override has may only be removed), a text of the wrong shape and a text that is too long. A
// refusal is a module.ValidationError with pointers into {"strings": in}. A save announces strings.changed.
func (a *App) putStrings(ctx context.Context, siteID int64, in []adminapi.StringIn, by int64) error {
	s, err := a.sites.ByID(ctx, siteID)
	if err != nil {
		return err
	}
	ths := a.siteThemes(s)
	known, err := a.knownKeys(ctx, siteID, ths)
	if err != nil {
		return err
	}
	rows, err := a.texts.List(ctx, siteID)
	if err != nil {
		return err
	}
	overridden := map[string]bool{}
	for _, r := range rows {
		overridden[r.Key] = true
	}
	langs := map[string]bool{}
	for _, l := range siteLocales(s) {
		langs[l] = true
	}
	var errs []module.FieldError
	refuse := func(i int, field, msg string) {
		errs = append(errs, module.FieldError{Pointer: fmt.Sprintf("/strings/%d/%s", i, field), Message: msg})
	}
	seen := map[[2]string]bool{}
	changes := make([]texts.Change, 0, len(in))
	for i, e := range in {
		if !langs[e.Locale] {
			refuse(i, "locale", "not a language of this site")
			continue
		}
		if seen[[2]string{e.Locale, e.Key}] {
			refuse(i, "key", "this language and key are already in the list")
			continue
		}
		seen[[2]string{e.Locale, e.Key}] = true
		if _, ok := known[e.Key]; !ok {
			switch {
			case !overridden[e.Key]:
				refuse(i, "key", "no theme, module or core text has this key")
			case !texts.Empty(e.Text):
				refuse(i, "text", "this key is no longer used: its override can only be removed")
			default:
				changes = append(changes, texts.Change{Locale: e.Locale, Key: e.Key})
			}
			continue
		}
		if texts.Empty(e.Text) {
			changes = append(changes, texts.Change{Locale: e.Locale, Key: e.Key})
			continue
		}
		m, err := theme.ParseMessage(e.Text)
		if err != nil {
			refuse(i, "text", err.Error())
			continue
		}
		if msg := checkText(m, a.pluralKey(ths, e.Key), e.Locale); msg != "" {
			refuse(i, "text", msg)
			continue
		}
		v, _ := json.Marshal(m)
		changes = append(changes, texts.Change{Locale: e.Locale, Key: e.Key, Value: v})
	}
	if len(errs) > 0 {
		return module.ValidationError{Errors: errs}
	}
	if err := a.texts.Put(ctx, siteID, changes, by); err != nil {
		return err
	}
	a.events.Publish(ctx, events.Event{Name: events.StringsChanged, SiteID: siteID})
	return nil
}

// checkText is why m cannot override, in locale, a key whose shipped texts are plural (or not); "" when it can. A
// plural m needs a text for every form a whole count can pick in locale, and "other".
func checkText(m theme.Message, plural bool, locale string) string {
	switch {
	case plural && !m.Plural():
		return "this text has plural forms: send an object of forms"
	case !plural && m.Plural():
		return "this text has no plural forms: send a string"
	}
	texts := []string{m.Text()}
	if m.Plural() {
		forms := m.Forms()
		var lack []string
		for _, f := range theme.PluralForms(locale) {
			if forms[f] == "" {
				lack = append(lack, f)
			}
		}
		if len(lack) > 0 {
			return "a text with plural forms needs every form of this language: " + strings.Join(lack, ", ")
		}
		texts = slices.Collect(maps.Values(forms))
	}
	for _, t := range texts {
		if utf8.RuneCountInString(t) > maxStringLen {
			return fmt.Sprintf("at most %d characters", maxStringLen)
		}
	}
	return ""
}

// stringsTableFor is stringsTable with only locale's rows ("": every language); a locale the site lacks is
// adminapi.ErrStringsLocale.
func (a *App) stringsTableFor(ctx context.Context, siteID int64, locale string) (adminapi.StringsOut, error) {
	out, err := a.stringsTable(ctx, siteID)
	if err != nil || locale == "" {
		return out, err
	}
	if !slices.Contains(out.Locales, locale) {
		return adminapi.StringsOut{}, errUnknownLocale
	}
	out.Locales = []string{locale}
	for i, k := range out.Keys {
		out.Keys[i].Langs = map[string]adminapi.StringLangOut{locale: k.Langs[locale]}
	}
	return out, nil
}

// errUnknownLocale: the table was asked for a language the site does not have.
var errUnknownLocale = adminapi.ErrStringsLocale
