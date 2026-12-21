package theme

import (
	"fmt"
	"sync"
)

// alias maps a renamed template name to the one that replaced it.
type alias struct{ to, since string }

var (
	aliasMu sync.RWMutex
	aliases = map[string]alias{}
)

// Alias keeps a renamed template name working: a lookup of old (First, include) finds the template to
// when the theme does not define old itself, and logs one deprecation warning per theme. Call it at
// startup, before themes are loaded; since is the core version that renamed the template.
func Alias(old, to, since string) {
	if old == "" || to == "" || old == to {
		panic(fmt.Sprintf("theme.Alias(%q, %q): need two different names", old, to))
	}
	aliasMu.Lock()
	aliases[old] = alias{to: to, since: since}
	aliasMu.Unlock()
}

// Deprecated logs once per theme and old that old is deprecated since the given version.
// A Handle that is not a theme's own (the registration stub) logs the same text without the theme id.
func Deprecated(h Handle, old, replacement, since string) {
	if hh, ok := h.(*handle); ok {
		hh.t.deprecated(old, replacement, since)
		return
	}
	h.Warn("deprecated:"+old, deprecationMessage("", old, replacement, since))
}

func deprecationMessage(themeID, old, replacement, since string) string {
	prefix := ""
	if themeID != "" {
		prefix = fmt.Sprintf("theme %q: ", themeID)
	}
	return fmt.Sprintf("%s%q is deprecated since %s, use %q", prefix, old, since, replacement)
}

// deprecated logs once per theme; an open Trace (dev) gets the warning every time.
func (t *Theme) deprecated(old, replacement, since string) {
	msg := deprecationMessage(t.Manifest.ID, old, replacement, since)
	if tr := currentTrace(); tr != nil {
		tr.warn(msg)
	}
	t.warnOnce("deprecated:"+old, msg)
}

// resolve finds the template to run for name: name itself when the theme defines it, else the
// template an alias points to (warned once). It reports false when neither is defined.
func (t *Theme) resolve(name string) (string, bool) {
	if t.Has(name) {
		return name, true
	}
	aliasMu.RLock()
	a, ok := aliases[name]
	aliasMu.RUnlock()
	if !ok || !t.Has(a.to) {
		return "", false
	}
	t.deprecated(name, a.to, a.since)
	return a.to, true
}
