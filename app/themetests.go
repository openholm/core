package app

import (
	"context"
	"fmt"
	"regexp"
	"slices"

	"openholm.com/core/db"
	"openholm.com/core/events"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

// A theme test shows a share of a site's visitors another theme. Saving, starting, stopping and deleting run under
// the switch lock, like a theme switch: each decides from the theme and the test it reads there.

const (
	maxTestArms  = 3
	maxTestShare = 99 // of one arm and of all arms together: the current theme keeps at least one percent
)

var testNameRule = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// underSwitchLock runs fn with the site as the database has it now, holding the switch lock.
func (a *App) underSwitchLock(ctx context.Context, siteID int64, fn func(s site.Site) error) error {
	a.switchMu.Lock()
	defer a.switchMu.Unlock()
	return db.Hold(ctx, a.db, switchLock(siteID), func() error {
		a.freshSwitches()
		s, err := a.sites.ByID(ctx, siteID)
		if err != nil {
			return err
		}
		return fn(s)
	})
}

// SaveThemeTest stores the site's test as a draft, in place of an earlier one. A running test is
// site.ErrTestRunning, a name, theme or share that does not fit a module.ValidationError. by is the user.
func (a *App) SaveThemeTest(ctx context.Context, siteID int64, name string, arms []site.Arm, by int64) error {
	return a.underSwitchLock(ctx, siteID, func(s site.Site) error {
		if s.Test != nil && s.Test.Running {
			return site.ErrTestRunning
		}
		if errs := a.checkThemeTest(s.Theme, name, arms); len(errs) > 0 {
			return module.ValidationError{Errors: errs}
		}
		if err := a.sites.SaveTest(ctx, siteID, name, arms, by); err != nil {
			return err
		}
		a.events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: siteID})
		a.enqueueScan(ctx)
		return nil
	})
}

// checkThemeTest says what is wrong with a test of a site on theme current.
func (a *App) checkThemeTest(current, name string, arms []site.Arm) []module.FieldError {
	var errs []module.FieldError
	add := func(ptr, msg string) { errs = append(errs, module.FieldError{Pointer: ptr, Message: msg}) }
	if !testNameRule.MatchString(name) {
		add("/name", "use 1 to 40 small letters, digits and hyphens, starting with a letter or a digit")
	}
	if len(arms) < 1 || len(arms) > maxTestArms {
		add("/arms", fmt.Sprintf("a test has 1 to %d themes besides the current one", maxTestArms))
		return errs
	}
	sum, shares := 0, true
	seen := map[string]bool{}
	for i, arm := range arms {
		at := fmt.Sprintf("/arms/%d", i)
		switch {
		case arm.Theme == current:
			add(at+"/theme", "this is the current theme")
		case a.themes()[arm.Theme] == nil:
			add(at+"/theme", "no such theme")
		case seen[arm.Theme]:
			add(at+"/theme", "this theme is in the test already")
		}
		seen[arm.Theme] = true
		if arm.Share < 1 || arm.Share > maxTestShare {
			add(at+"/share", fmt.Sprintf("a share is 1 to %d percent", maxTestShare))
			shares = false
		}
		sum += arm.Share
	}
	if shares && sum > maxTestShare {
		add("/arms", fmt.Sprintf("the shares together are at most %d percent", maxTestShare))
	}
	return errs
}

// StartThemeTest starts the site's draft, after switching on the modules in enable: enable and the modules its themes
// require are checked like SwitchTheme's. Without a test it is site.ErrNoTest, with a running one
// site.ErrTestRunning. A refusal changes nothing. by is the user.
func (a *App) StartThemeTest(ctx context.Context, siteID int64, enable []string, by int64) error {
	return a.underSwitchLock(ctx, siteID, func(s site.Site) error {
		if s.Test == nil {
			return site.ErrNoTest
		}
		if s.Test.Running {
			return site.ErrTestRunning
		}
		var arms []string
		for _, arm := range s.Test.Arms {
			arms = append(arms, arm.Theme)
		}
		if err := a.switchOnThemeModules(ctx, siteID, arms, enable, by); err != nil {
			return err
		}
		if err := a.sites.StartTest(ctx, siteID, a.now(), by); err != nil {
			return err
		}
		a.events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: siteID})
		return nil
	})
}

// StopThemeTest ends the running test and leaves the site on theme keep: the current one or one of the test, any
// other is site.ErrUnknownTheme, as is one the build lacks. Without a running test it is site.ErrNoTest: a draft has
// nothing to stop, and switching to one of its themes would pass by the module check of the start.
func (a *App) StopThemeTest(ctx context.Context, siteID int64, keep string, by int64) error {
	return a.underSwitchLock(ctx, siteID, func(s site.Site) error {
		if s.Test == nil || !s.Test.Running {
			return site.ErrNoTest
		}
		if a.themes()[keep] == nil || !slices.Contains(s.Themes(), keep) {
			return fmt.Errorf("theme %q is %w", keep, site.ErrUnknownTheme)
		}
		if keep == s.Theme {
			if err := a.sites.DeleteTest(ctx, siteID); err != nil {
				return err
			}
		} else {
			// The new theme ends the running test in the same transaction.
			if err := a.sites.SetTheme(ctx, siteID, keep); err != nil {
				return err
			}
			a.events.Publish(ctx, events.Event{Name: events.ThemeSwitched, SiteID: siteID})
		}
		a.events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: siteID})
		return nil
	})
}

// DeleteThemeTest removes the site's draft; without a test it does nothing. A running test is site.ErrTestRunning.
func (a *App) DeleteThemeTest(ctx context.Context, siteID int64) error {
	return a.underSwitchLock(ctx, siteID, func(s site.Site) error {
		if s.Test == nil {
			return nil
		}
		if s.Test.Running {
			return site.ErrTestRunning
		}
		if err := a.sites.DeleteTest(ctx, siteID); err != nil {
			return err
		}
		a.events.Publish(ctx, events.Event{Name: events.SiteChanged, SiteID: siteID})
		return nil
	})
}

// testActive reports whether the site's test is shown to visitors: it runs and every one of its themes is in the
// build. Otherwise the site shows its current theme alone.
func (a *App) testActive(s site.Site) bool {
	if s.Test == nil || !s.Test.Running {
		return false
	}
	themes := a.themes()
	for _, arm := range s.Test.Arms {
		if themes[arm.Theme] == nil {
			return false
		}
	}
	return true
}

// shownThemes are the themes visitors of the site may get: the current one, and those of a running test.
func shownThemes(s site.Site) []string {
	if s.Test != nil && s.Test.Running {
		return s.Themes()
	}
	return []string{s.Theme}
}
