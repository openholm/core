package theme

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/feature/plural"
	"golang.org/x/text/language"
)

// pluralForms are the CLDR categories a plural object may use.
var pluralForms = map[string]plural.Form{
	"zero": plural.Zero, "one": plural.One, "two": plural.Two,
	"few": plural.Few, "many": plural.Many, "other": plural.Other,
}

// Message is one string of a theme or a module: a plain text, or one text per plural category.
type Message struct {
	text  string
	forms map[plural.Form]string // nil for a plain string
}

// loadI18n reads <dir>/i18n/<locale>.json: each value is a string or a plural object keyed by CLDR category.
// A missing directory means no strings; a bad file is an error that names it.
func loadI18n(fsys fs.FS) (map[string]map[string]Message, error) {
	files, err := fs.Glob(fsys, "i18n/*.json")
	if err != nil {
		return nil, err
	}
	tables := map[string]map[string]Message{}
	for _, name := range files {
		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		table, err := ParseMessages(body)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", name, err)
		}
		tables[strings.TrimSuffix(path.Base(name), ".json")] = table
	}
	return tables, nil
}

// PlainMessage is a message of one text, without plural forms.
func PlainMessage(s string) Message { return Message{text: s} }

// ParseMessages reads a strings file: a JSON object whose values are strings or plural objects keyed by CLDR
// category ("one", "few", "many", "other", ...).
func ParseMessages(body []byte) (map[string]Message, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	table := make(map[string]Message, len(raw))
	for key, v := range raw {
		var s string
		if json.Unmarshal(v, &s) == nil {
			table[key] = Message{text: s}
			continue
		}
		var obj map[string]string
		if err := json.Unmarshal(v, &obj); err != nil {
			return nil, fmt.Errorf("key %q: want a string or an object of strings", key)
		}
		m := Message{forms: map[plural.Form]string{}}
		for cat, text := range obj {
			f, ok := pluralForms[cat]
			if !ok {
				return nil, fmt.Errorf("key %q: unknown plural category %q", key, cat)
			}
			m.forms[f] = text
		}
		table[key] = m
	}
	return table, nil
}

// pick is the text of m for count (nil: no count given) in locale; ok is false when m has no usable text.
func (m Message) pick(locale string, count *int) (string, bool) {
	if m.forms == nil {
		return m.text, true
	}
	if count != nil {
		if t, ok := m.forms[plural.Cardinal.MatchPlural(language.Make(locale), *count, 0, 0, 0, 0)]; ok {
			return t, true
		}
	}
	t, ok := m.forms[plural.Other]
	return t, ok
}

// Locales lists, sorted, the languages the theme has strings for (i18n/<locale>.json).
func (t *Theme) Locales() []string { return slices.Sorted(maps.Keys(t.i18n)) }

// HasString reports whether i18n/<locale>.json of the theme has key.
func (t *Theme) HasString(locale, key string) bool {
	_, ok := t.i18n[locale][key]
	return ok
}

// T is the string key for locale, with {{.Count}} replaced by the count when one is given. A plural object
// picks its form by the CLDR rule of locale; without a count it gives its "other" form. A key the locale
// lacks falls back to defaultLocale, then to the key itself; each fallback is logged once per theme, locale
// and key. An empty locale means defaultLocale. The result is plain text: html/template escapes it.
func (t *Theme) T(locale, defaultLocale, key string, count ...int) string {
	return t.TWith(nil, locale, defaultLocale, key, count...)
}

// Strings are messages by locale and key: the modules' public strings (module.Registrar.PublicStrings).
type Strings map[string]map[string]Message

// has reports whether any language of s has key.
func (s Strings) has(key string) bool {
	for _, m := range s {
		if _, ok := m[key]; ok {
			return true
		}
	}
	return false
}

// TWith is T with extra consulted after the theme in each language: the theme's locale, extra's locale, the theme's
// defaultLocale, extra's defaultLocale, then the key. A nil t has no strings of its own (a site whose theme is not
// installed) and logs nothing.
func (t *Theme) TWith(extra Strings, locale, defaultLocale, key string, count ...int) string {
	var n *int
	if len(count) > 0 {
		n = &count[0]
	}
	if locale == "" {
		locale = defaultLocale
	}
	withCount := func(s string) string {
		if n != nil {
			s = strings.ReplaceAll(s, "{{.Count}}", strconv.Itoa(*n))
		}
		return s
	}
	for i, loc := range []string{locale, defaultLocale} {
		if i == 1 && loc == locale {
			break
		}
		if t != nil {
			if m, ok := t.i18n[loc][key]; ok {
				if s, ok := m.pick(loc, n); ok {
					return withCount(s)
				}
			}
		}
		if m, ok := extra[loc][key]; ok {
			if s, ok := m.pick(loc, n); ok {
				return withCount(s)
			}
		}
		if t != nil {
			msg := "theme string missing for locale"
			if extra.has(key) {
				msg = "module string missing for locale"
			}
			t.warnOnce("i18n/"+loc+"/"+key, msg)
		}
	}
	return key
}
