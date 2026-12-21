package menus

import (
	"cmp"
	"net/url"
	"slices"
	"strings"

	"openholm.com/core/module"
	"openholm.com/core/site"
)

// Resolve gives a page's address and title in a locale; ok is false when the page has no live entry there.
type Resolve func(typ, doc, locale string) (url, title string, ok bool)

// Links turns a slot's tree into what a template ranges over, in locale (M4c C3). A page item takes the page's
// address in locale and its label for locale, else the page's title; it is left out, with its children, when
// the page has no live entry in locale (or resolve is nil). A link item keeps its URL as typed (a path is never
// given a language prefix) and takes its label for locale, else the site default language's. Hidden items are
// left out. Active marks page items of the document current; ActiveChild the items above an Active one.
// Siblings sort by weight, then label.
func Links(tree []Item, s site.Site, locale, current string, resolve Resolve) []module.MenuLink {
	type entry struct {
		link   module.MenuLink
		weight int
	}
	var out []entry
	for _, it := range tree {
		if it.Hidden {
			continue
		}
		var l module.MenuLink
		switch it.Kind {
		case KindPage:
			if resolve == nil {
				continue
			}
			href, title, ok := resolve(it.Type, it.Doc, locale)
			if !ok {
				continue
			}
			l.URL, l.Label = href, cmp.Or(it.Labels[locale], title)
			l.Active = current != "" && it.Doc == current
		case KindLink:
			l.URL, l.Label = it.URL, cmp.Or(it.Labels[locale], it.Labels[s.DefaultLocale])
			if l.Label == "" {
				continue
			}
			l.External = external(it.URL, s)
		default:
			continue
		}
		l.Children = Links(it.Children, s, locale, current, resolve)
		for _, c := range l.Children {
			if c.Active || c.ActiveChild {
				l.ActiveChild = true
			}
		}
		out = append(out, entry{l, it.Weight})
	}
	slices.SortStableFunc(out, func(a, b entry) int {
		return cmp.Or(cmp.Compare(a.weight, b.weight), strings.Compare(a.link.Label, b.link.Label))
	})
	links := make([]module.MenuLink, len(out))
	for i, e := range out {
		links[i] = e.link
	}
	return links
}

// external reports whether u is an absolute URL to a host other than the site's.
func external(u string, s site.Site) bool {
	p, err := url.Parse(u)
	if err != nil || p.Host == "" {
		return false
	}
	h := site.NormalizeHost(p.Host)
	return h != site.NormalizeHost(s.Host) && h != site.NormalizeHost(s.PrimaryHost)
}
