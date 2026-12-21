package app

import (
	"context"
	"fmt"

	"openholm.com/core/site"
)

// AddLocale adds a language to a site. The code must be a valid language code the site does
// not have yet; then every registered LocaleGuard must accept it (a code equal to a page address is
// refused by content, for example). A guard's error comes back as it is: site.Refused marks a refusal,
// anything else is a failure.
func (a *App) AddLocale(ctx context.Context, siteID int64, code string) error {
	if err := site.CheckLocale(code); err != nil {
		return err
	}
	s, err := a.sites.ByID(ctx, siteID)
	if err != nil {
		return err
	}
	if s.HasLocale(code) {
		return fmt.Errorf("site: %q: %w", code, site.ErrLocaleExists)
	}
	for _, g := range a.localeGuards {
		if err := g(ctx, siteID, code); err != nil {
			return err
		}
	}
	return a.sites.AddLocale(ctx, siteID, code)
}
