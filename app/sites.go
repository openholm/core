package app

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"openholm.com/core/adminapi"
	"openholm.com/core/events"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// CreateSite creates a site with its first host and default language, for the CLI and the
// admin alike: the host is checked like an added one (checkHost), so is refused when it is not a plain host name
// (site.ErrInvalidHost), the admin host (site.ErrAdminHost) or a host of another site (site.ErrHostTaken); so is a
// theme that is not installed (site.ErrUnknownTheme). Settings keep their defaults, so the site starts hidden from
// search engines; it is served at once.
func (a *App) CreateSite(ctx context.Context, in site.CreateInput) (site.Site, error) {
	h, err := a.checkHost(in.Host)
	if err != nil {
		return site.Site{}, err
	}
	in.Host = h
	if in.Theme != "" && a.themes()[in.Theme] == nil {
		return site.Site{}, fmt.Errorf("theme %q is %w", in.Theme, site.ErrUnknownTheme)
	}
	return a.sites.Create(ctx, in)
}

// checkHost cleans a typed host (site.CleanHost) and refuses the admin host.
func (a *App) checkHost(raw string) (string, error) {
	h, err := site.CleanHost(raw)
	if err != nil {
		return "", err
	}
	if a.cfg.AdminHost != "" && h == a.cfg.AdminHost {
		return "", fmt.Errorf("host %q is %w", h, site.ErrAdminHost)
	}
	return h, nil
}

// AddHost adds a host to the site, for the CLI and the admin alike, and returns it cleaned: what is
// not a plain host name is site.ErrInvalidHost, the admin host site.ErrAdminHost, a host of any site
// site.ErrHostTaken. It answers at once, the TLS ask endpoint included.
func (a *App) AddHost(ctx context.Context, siteID int64, raw string) (string, error) {
	h, err := a.checkHost(raw)
	if err != nil {
		return "", err
	}
	if err := a.sites.AddHost(ctx, siteID, h); err != nil {
		return "", err
	}
	a.events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: siteID})
	return h, nil
}

// RemoveHost removes a host of the site; the primary and the last one stay (site.ErrPrimaryHost, site.ErrLastHost).
func (a *App) RemoveHost(ctx context.Context, siteID int64, host string) error {
	if err := a.sites.RemoveHost(ctx, siteID, host); err != nil {
		return err
	}
	a.events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: siteID})
	return nil
}

// SetPrimaryHost makes a host of the site its primary one: absolute URLs use it and the other hosts answer 301 to
// it. site.changed drops the site's render cache.
func (a *App) SetPrimaryHost(ctx context.Context, siteID int64, host string) error {
	if err := a.sites.SetPrimaryHost(ctx, siteID, host); err != nil {
		return err
	}
	a.events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: siteID})
	return nil
}

// themeList is every installed theme, by id.
func (a *App) themeList() []theme.Manifest {
	themes := a.themes()
	out := make([]theme.Manifest, 0, len(themes))
	for _, id := range slices.Sorted(maps.Keys(themes)) {
		out = append(out, themes[id].Manifest)
	}
	return out
}

// SwitchTheme switches the site to the compiled theme id, at once: the modules in enable are
// switched on first (with what they need), then the site's theme is set and theme.switched and site.changed drop
// its render cache. A theme that is not in the build is site.ErrUnknownTheme, a switch while a theme test runs
// site.ErrTestRunning; enable may only name modules the theme requires that are off on the site, any other is refused
// with *adminapi.NotNeededError; a theme requiring a module that is off on the site and not in enable is refused with
// *adminapi.ModulesOffError. A refusal changes nothing. Content keeps the blocks of the old theme. by is the user.
func (a *App) SwitchTheme(ctx context.Context, siteID int64, id string, enable []string, by int64) error {
	return a.underSwitchLock(ctx, siteID, func(s site.Site) error {
		if a.themes()[id] == nil {
			return fmt.Errorf("theme %q is %w", id, site.ErrUnknownTheme)
		}
		if s.Test != nil && s.Test.Running {
			return site.ErrTestRunning
		}
		if err := a.switchOnThemeModules(ctx, siteID, []string{id}, enable, by); err != nil {
			return err
		}
		if s.Theme == id {
			return nil
		}
		if err := a.sites.SetTheme(ctx, siteID, id); err != nil {
			return err
		}
		a.events.Publish(ctx, events.Event{Name: events.ThemeSwitched, SiteID: siteID})
		a.events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: siteID})
		return nil
	})
}

// switchOnThemeModules switches on the modules in enable for a site that is to show the themes ids; the caller holds
// the switch lock. enable may only name modules those themes require (not their optional ones) that are off on the
// site, and must name them all; else nothing changes. A theme that is not in the build requires nothing.
func (a *App) switchOnThemeModules(ctx context.Context, siteID int64, ids, enable []string, by int64) error {
	required := map[string]bool{}
	for _, id := range ids {
		if t := a.themes()[id]; t != nil {
			for name := range t.Manifest.Requires.Modules {
				required[name] = true
			}
		}
	}
	needed := map[string]bool{}
	var off []string
	for _, name := range slices.Sorted(maps.Keys(required)) {
		on, err := a.moduleOn(ctx, siteID, name)
		if err != nil {
			return err
		}
		if on {
			continue
		}
		needed[name] = true
		if !slices.Contains(enable, name) {
			off = append(off, name)
		}
	}
	var stray []string
	for _, name := range enable {
		if !needed[name] && !slices.Contains(stray, name) {
			stray = append(stray, name)
		}
	}
	if len(stray) > 0 {
		slices.Sort(stray)
		return &adminapi.NotNeededError{Modules: stray}
	}
	if len(off) > 0 {
		return &adminapi.ModulesOffError{Modules: off}
	}
	for _, name := range enable {
		if err := a.setModule(ctx, siteID, name, true, by); err != nil {
			return err
		}
	}
	return nil
}
