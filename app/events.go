package app

import (
	"context"
	"log/slog"

	"openholm.com/core/adminapi"
	"openholm.com/core/events"
)

// cachePriority runs the render cache's drops after every other subscriber: a page rendered right after
// the drop must already see what an index or another cache updated for the same event.
const cachePriority = 1000

// indexPriority runs the reference index before the caches: what it records is there for whoever reacts next.
const indexPriority = 0

// subscribeIndex keeps the reference index of the files up to date with the entries and the settings.
// It is wired in every process, so a CLI write that announces its change (content put) updates the index too;
// openholm media reindex repairs what was written without an event.
func (a *App) subscribeIndex() {
	a.events.Subscribe("content.*", indexPriority, a.indexContent)
	a.events.Subscribe(events.SettingsChanged, indexPriority, a.indexSettings)
}

// subscribeSchedules drops the schedules of an entry moved to the trash or erased, with their waiting runs: a
// restore does not bring them back. A failure is logged; a run left behind finds no entry and drops its row then.
func (a *App) subscribeSchedules() {
	drop := func(ctx context.Context, e events.Event) {
		if e.SiteID == 0 || e.Type == "" || e.Entry == "" {
			return
		}
		n, err := adminapi.DropSchedules(ctx, a.schedules, a.jobs, e.SiteID, e.Type, e.Entry, "")
		if err != nil {
			slog.ErrorContext(ctx, "schedules: drop of a removed entry", "site", e.SiteID, "type", e.Type, "entry", e.Entry, "err", err)
		}
		if n > 0 {
			a.events.Publish(ctx, events.Event{Name: events.SchedulesChanged, SiteID: e.SiteID, Type: e.Type, Doc: e.Doc, Entry: e.Entry, Locale: e.Locale})
		}
	}
	for _, name := range []string{events.ContentTrashed, events.ContentDeleted} {
		a.events.Subscribe(name, indexPriority, drop)
	}
}

// subscribeCache drops what an event changes from the render cache. Draft saves are not
// public, so content.saved drops nothing. The drops run in every copy of Openholm on the database
// (SubscribeEverywhere): the others replay the event from the change log.
func (a *App) subscribeCache() {
	c := a.cache
	content := func(_ context.Context, e events.Event) {
		if e.SiteID == 0 || e.Doc == "" {
			a.dropSite(e.SiteID)
			return
		}
		c.Drop(e.SiteID, "doc:"+e.Doc, "type:"+e.Type)
	}
	// A trashed entry leaves the site as an unpublished one does.
	for _, name := range []string{events.ContentPublished, events.ContentUnpublished, events.ContentTrashed, events.ContentDeleted} {
		a.events.SubscribeEverywhere(name, cachePriority, content)
	}
	a.events.SubscribeEverywhere(events.MenusChanged, cachePriority, func(_ context.Context, e events.Event) {
		if e.SiteID == 0 {
			c.DropAll()
			return
		}
		c.Drop(e.SiteID, "menus")
	})
	// A settings change (redirects included), a site or a theme change can touch any page of the site.
	// A module switched on or off adds or removes routes, fallbacks and template parts.
	for _, name := range []string{events.SettingsChanged, events.SiteChanged, events.ThemeSwitched, events.ModuleEnabled, events.ModuleDisabled} {
		a.events.SubscribeEverywhere(name, cachePriority, func(_ context.Context, e events.Event) { a.dropSite(e.SiteID) })
	}
	// A file's new bytes, focal point, hide or trash drop the pages that show it (img tags them).
	for _, name := range []string{events.MediaReplaced, events.MediaUpdated, events.MediaDeleted} {
		a.events.SubscribeEverywhere(name, cachePriority, func(_ context.Context, e events.Event) {
			if e.Media != "" {
				c.Drop(e.SiteID, "media:"+e.Media)
			}
		})
	}
	// A module's own data changed (GitHub releases): drop the pages that were tagged with it.
	a.events.SubscribeEverywhere(events.CacheDrop, cachePriority, a.dropTag)
	// A fragment may show anything of its site, so every core event that changes public output drops them all. A
	// draft save, an upload (no page shows a new file yet) and the modules' own events (forms.submitted) keep them.
	for _, name := range fragmentEvents {
		a.events.SubscribeEverywhere(name, cachePriority, func(context.Context, events.Event) { c.DropFragments() })
	}
}

// fragmentEvents are the events that drop every cached fragment.
var fragmentEvents = []string{
	events.ContentPublished, events.ContentUnpublished, events.ContentTrashed, events.ContentDeleted,
	events.MenusChanged, events.SettingsChanged, events.StringsChanged, events.SiteChanged, events.ThemeSwitched,
	events.ModuleEnabled, events.ModuleDisabled,
	events.MediaReplaced, events.MediaUpdated, events.MediaDeleted,
	events.CacheDrop,
}

// dropTag handles cache.drop: the site's pages carrying the tag go (site 0 = every site), and so do all
// fragments. An event without a tag drops nothing; it is logged once, as it is a module's bug.
func (a *App) dropTag(ctx context.Context, e events.Event) {
	if e.Tag == "" {
		a.emptyDropWarned.Do(func() {
			slog.WarnContext(ctx, "cache.drop without a tag ignored", "site", e.SiteID)
		})
		return
	}
	if e.SiteID != 0 {
		a.cache.Drop(e.SiteID, e.Tag)
		return
	}
	list, err := a.sites.List(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "cache.drop: list sites failed, dropping the whole cache", "err", err)
		a.cache.DropAll()
		return
	}
	for _, s := range list {
		a.cache.Drop(s.ID, e.Tag)
	}
}

// dropMediaPages drops the site's pages that show the file pid, and the fragments, when its uploaded variants changed and
// the file did not: a cache.drop of the file's tag, so the other copies drop them too.
func (a *App) dropMediaPages(siteID int64, pid string) {
	a.events.Publish(context.Background(), events.Event{Name: events.CacheDrop, SiteID: siteID, Tag: "media:" + pid})
}

// dropSite drops the site's pages and fragments; site 0 (installation-wide) drops everything.
func (a *App) dropSite(siteID int64) {
	if siteID == 0 {
		a.cache.DropAll()
		return
	}
	a.cache.DropSite(siteID)
}
