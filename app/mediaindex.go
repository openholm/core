package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"

	"openholm.com/core/adminapi"
	"openholm.com/core/db"
	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

// collectionDef returns the declaration of an editable type.
func (a *App) collectionDef(typ string) (module.CollectionDef, bool) {
	for _, c := range a.collections {
		if c.def.Type == typ {
			return c.def, true
		}
	}
	return module.CollectionDef{}, false
}

// themeIDs are the ids of the compiled themes, sorted.
func (a *App) themeIDs() []string { return slices.Sorted(maps.Keys(a.themes())) }

// entryUses reads the uses of entry e of def on a site: its draft's and its live copy's, by the block types of
// every compiled theme, so a block of a theme the site no longer uses keeps its files' uses exact.
func (a *App) entryUses(siteID int64, def module.CollectionDef, e module.Entry) media.EntryUses {
	themes := a.themeIDs()
	u := media.EntryUses{
		Owner: media.EntryOwner{SiteID: siteID, Type: def.Type, DocID: e.DocID, EntryID: e.ID, Locale: e.Locale},
		Draft: adminapi.EntryRefs(def, themes, e.Fields, e.Blocks),
	}
	if e.Live != nil {
		u.Live = adminapi.EntryRefs(def, themes, e.Live.Fields, e.Live.Blocks)
	}
	return u
}

// indexContent records the uses of the entry a content event names, as it is now: the entry is read again, so
// events running out of order still leave its last state. A deleted entry, or one that is gone, has none. A trashed
// entry keeps the uses it had: it may come back, so its files must not look unused (its purge is content.deleted).
// A failure is logged; openholm media reindex repairs it.
func (a *App) indexContent(ctx context.Context, e events.Event) {
	if e.SiteID == 0 || e.Entry == "" || e.Name == events.ContentTrashed {
		return
	}
	def, ok := a.collectionDef(e.Type)
	if !ok && e.Name != events.ContentDeleted {
		return // not an editable type: nothing the index reads
	}
	a.indexMu.Lock()
	defer a.indexMu.Unlock()
	a.logIndex(ctx, e, db.Hold(ctx, a.db, indexLock(e.SiteID), func() error {
		if e.Name == events.ContentDeleted {
			return a.media.UnindexEntry(ctx, e.SiteID, e.Entry)
		}
		en, err := def.Impl.Get(ctx, e.SiteID, e.Entry)
		switch {
		case errors.Is(err, module.ErrEntryNotFound):
			return a.media.UnindexEntry(ctx, e.SiteID, e.Entry)
		case err != nil:
			return err
		}
		u := a.entryUses(e.SiteID, def, en)
		return a.media.IndexEntry(ctx, u.Owner, u.Draft, u.Live)
	}))
}

// indexLock is the row lock that orders a site's reference index updates across the copies of Openholm, so
// the last one reads the newest entry there too; indexMu is the fast path inside a copy.
func indexLock(siteID int64) string { return "app.index:" + strconv.FormatInt(siteID, 10) }

// indexSettings records the uses of a settings group's value; an installation group's on every site.
func (a *App) indexSettings(ctx context.Context, e events.Event) {
	g, ok := a.settings.Group(e.Group)
	if !ok {
		return // not a settings group (redirects)
	}
	ids := []int64{e.SiteID}
	if e.SiteID == 0 {
		all, err := a.sites.List(ctx)
		if err != nil {
			a.logIndex(ctx, e, err)
			return
		}
		ids = ids[:0]
		for _, s := range all {
			ids = append(ids, s.ID)
		}
	}
	a.indexMu.Lock()
	defer a.indexMu.Unlock()
	for _, id := range ids {
		a.logIndex(ctx, e, db.Hold(ctx, a.db, indexLock(id), func() error {
			refs, err := a.settingRefs(ctx, id, g)
			if err != nil {
				return err
			}
			return a.media.IndexSettings(ctx, id, g.ID, refs)
		}))
	}
}

// settingRefs reads the uses of group g's value on a site, at /settings/<group>/<field>.
func (a *App) settingRefs(ctx context.Context, siteID int64, g module.SettingsGroup) ([]media.Ref, error) {
	v, err := a.settings.Get(ctx, siteID, g.ID)
	if err != nil {
		return nil, err
	}
	return media.ValueRefs(g.Schema, v, "/settings/"+g.ID), nil
}

func (a *App) logIndex(ctx context.Context, e events.Event, err error) {
	if err != nil {
		slog.ErrorContext(ctx, "media index: not updated; run openholm media reindex", "event", e.Name, "site", e.SiteID,
			"entry", e.Entry, "group", e.Group, "err", err)
	}
}

// mediaReindex runs "media reindex [--host H]": the index of every site, or of the site of H, is rebuilt from
// the entries and settings as they are.
func (a *App) mediaReindex(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("media reindex", flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	host := flags.String("host", "", "site host (default: every site)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("media reindex: unexpected arguments %q", flags.Args())
	}
	var sites []site.Site
	if *host != "" {
		s, err := a.sites.ByHost(ctx, site.NormalizeHost(*host))
		if err != nil {
			return fmt.Errorf("media reindex: host %q: %w", *host, err)
		}
		sites = []site.Site{s}
	} else {
		var err error
		if sites, err = a.sites.List(ctx); err != nil {
			return fmt.Errorf("media reindex: %w", err)
		}
	}
	for _, s := range sites {
		n, err := a.reindexSite(ctx, s)
		if err != nil {
			return fmt.Errorf("media reindex: site %d: %w", s.ID, err)
		}
		fmt.Fprintf(a.stdout, "site %d: %d entries indexed\n", s.ID, n)
	}
	return nil
}

// reindexSite reads every entry of every editable type in each language of s, and every settings group, then
// replaces the site's index in one transaction. The entries in the trash keep the uses they have: no read finds them,
// but they may come back (their purge, content.deleted, clears them). It returns the number of entries.
func (a *App) reindexSite(ctx context.Context, s site.Site) (int, error) {
	a.indexMu.Lock()
	defer a.indexMu.Unlock()
	var n int
	err := db.Hold(ctx, a.db, indexLock(s.ID), func() error {
		var err error
		n, err = a.reindexSiteHeld(ctx, s)
		return err
	})
	return n, err
}

// reindexSiteHeld is reindexSite with the index locks held.
func (a *App) reindexSiteHeld(ctx context.Context, s site.Site) (int, error) {
	var entries []media.EntryUses
	var trashed []string
	for _, c := range a.collections {
		rows, err := c.def.Impl.Trash(ctx, s.ID)
		if err != nil {
			return 0, fmt.Errorf("%s trash: %w", c.def.Type, err)
		}
		for _, r := range rows {
			for _, e := range r.Entries {
				trashed = append(trashed, e.ID)
			}
		}
	}
	for _, c := range a.collections {
		for _, l := range s.Locales {
			rows, err := c.def.Impl.List(ctx, s.ID, l.Code)
			if err != nil {
				return 0, fmt.Errorf("%s %s: %w", c.def.Type, l.Code, err)
			}
			for _, r := range rows {
				if r.ID == "" {
					continue // the document is not in this language
				}
				e, err := c.def.Impl.Get(ctx, s.ID, r.ID)
				if errors.Is(err, module.ErrEntryNotFound) {
					continue // deleted meanwhile
				}
				if err != nil {
					return 0, fmt.Errorf("%s %s: %w", c.def.Type, r.ID, err)
				}
				entries = append(entries, a.entryUses(s.ID, c.def, e))
			}
		}
	}
	var groups []media.SettingUses
	for _, g := range a.settings.Groups() {
		refs, err := a.settingRefs(ctx, s.ID, g)
		if err != nil {
			return 0, fmt.Errorf("settings %s: %w", g.ID, err)
		}
		groups = append(groups, media.SettingUses{Group: g.ID, Refs: refs})
	}
	// An entry restored meanwhile is indexed as it is now, not kept.
	var keep []string
	for _, id := range trashed {
		if !slices.ContainsFunc(entries, func(u media.EntryUses) bool { return u.Owner.EntryID == id }) {
			keep = append(keep, id)
		}
	}
	return len(entries), a.media.Reindex(ctx, s.ID, entries, groups, keep)
}
