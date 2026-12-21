package site

import (
	"context"
	"errors"
	"fmt"
	"regexp"
)

// Locale is one language of a site.
type Locale struct {
	Code   string // short lower-case BCP 47 tag ("en", "uk"): also the URL prefix and the hreflang value
	Hidden bool   // its pages answer 404; editors still see it
}

var (
	ErrInvalidLocale = errors.New("not a language code (two or three lower-case letters)")
	ErrLocaleExists  = errors.New("language already on the site")
	ErrNoLocale      = errors.New("language not on the site")
	// ErrLocaleRefused marks a module's refusal of a new language (a locale guard); see Refused.
	ErrLocaleRefused = errors.New("language refused")
)

// refusedErr keeps the text of a module's refusal and matches ErrLocaleRefused.
type refusedErr struct{ err error }

func (r refusedErr) Error() string   { return r.err.Error() }
func (r refusedErr) Unwrap() []error { return []error{r.err, ErrLocaleRefused} }

// Refused marks err, a module's reason not to add a language, so errors.Is(err, ErrLocaleRefused); its
// text stays the module's.
func Refused(err error) error { return refusedErr{err} }

var localeCode = regexp.MustCompile(`^[a-z]{2,3}$`)

// CheckLocale returns ErrInvalidLocale (wrapped, naming code) unless code is a short language tag like "en".
func CheckLocale(code string) error {
	if !localeCode.MatchString(code) {
		return fmt.Errorf("site: %q: %w", code, ErrInvalidLocale)
	}
	return nil
}

// HasLocale reports whether code is a language of s (shown or hidden).
func (s Site) HasLocale(code string) bool {
	_, ok := s.locale(code)
	return ok
}

func (s Site) locale(code string) (Locale, bool) {
	for _, l := range s.Locales {
		if l.Code == code {
			return l, true
		}
	}
	return Locale{}, false
}

type localeKey struct{}

// WithLocale returns ctx carrying the request language.
func WithLocale(ctx context.Context, code string) context.Context {
	return context.WithValue(ctx, localeKey{}, code)
}

// LocaleFrom returns the request language set by WithLocale; without one, the default language of
// the context's site; "" when there is neither.
func LocaleFrom(ctx context.Context) string {
	if l, ok := ctx.Value(localeKey{}).(string); ok {
		return l
	}
	s, _ := FromContext(ctx)
	return s.DefaultLocale
}

type unprefixedKey struct{}

// WithUnprefixed marks ctx as the request of a prefixed site that came without a language segment
// ("/about" where the pages live at "/en/about").
func WithUnprefixed(ctx context.Context) context.Context {
	return context.WithValue(ctx, unprefixedKey{}, true)
}

// Unprefixed reports whether the request is marked by WithUnprefixed: an address without a language
// segment on a prefixed site; the renderer decides whether it is a page. Never true on an unprefixed
// site or under "/_".
func Unprefixed(ctx context.Context) bool {
	v, _ := ctx.Value(unprefixedKey{}).(bool)
	return v
}
