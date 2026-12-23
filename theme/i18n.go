package theme

import (
	"encoding/json"
	"errors"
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
		m, err := ParseMessage(v)
		if err != nil {
			return nil, fmt.Errorf("key %q: %w", key, err)
		}
		table[key] = m
	}
	return table, nil
}

// ParseMessage reads one value of a strings file: a string, or an object of texts keyed by CLDR plural category.
func ParseMessage(raw json.RawMessage) (Message, error) {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return Message{text: s}, nil
	}
	var obj map[string]string
	if err := json.Unmarshal(raw, &obj); err != nil {
		return Message{}, errors.New("want a string or an object of strings")
	}
	m := Message{forms: map[plural.Form]string{}}
	for cat, text := range obj {
		f, ok := pluralForms[cat]
		if !ok {
			return Message{}, fmt.Errorf("unknown plural category %q", cat)
		}
		m.forms[f] = text
	}
	return m, nil
}

// pluralOrder is the CLDR order of the categories.
var pluralOrder = []string{"zero", "one", "two", "few", "many", "other"}

// PluralForms are the categories a whole count can pick in locale, and "other", in CLDR order.
func PluralForms(locale string) []string {
	tag := language.Make(locale)
	hit := map[plural.Form]bool{plural.Other: true}
	for n := 0; n <= 1000; n++ {
		hit[plural.Cardinal.MatchPlural(tag, n, 0, 0, 0, 0)] = true
	}
	var out []string
	for _, name := range pluralOrder {
		if hit[pluralForms[name]] {
			out = append(out, name)
		}
	}
	return out
}

// Plural reports whether m has one text per plural category.
func (m Message) Plural() bool { return m.forms != nil }

// HasOther reports whether m is plain or has the "other" form, the one used without a matching category.
func (m Message) HasOther() bool {
	if m.forms == nil {
		return true
	}
	_, ok := m.forms[plural.Other]
	return ok
}

// Forms are the texts of a plural m by CLDR category name; nil for a plain m.
func (m Message) Forms() map[string]string {
	if m.forms == nil {
		return nil
	}
	out := make(map[string]string, len(m.forms))
	for name, f := range pluralForms {
		if t, ok := m.forms[f]; ok {
			out[name] = t
		}
	}
	return out
}

// Text is the text of a plain m ("" for a plural one).
func (m Message) Text() string { return m.text }

// MarshalJSON writes m as a strings file holds it: a string, or an object keyed by CLDR category.
func (m Message) MarshalJSON() ([]byte, error) {
	if m.forms == nil {
		return json.Marshal(m.text)
	}
	return json.Marshal(m.Forms())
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

// Locales lists, sorted, the languages the theme has strings for (i18n/<locale>.json); none for a nil t.
func (t *Theme) Locales() []string {
	if t == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(t.i18n))
}

// HasString reports whether i18n/<locale>.json of the theme has key.
func (t *Theme) HasString(locale, key string) bool {
	_, ok := t.i18n[locale][key]
	return ok
}

// Message is the theme's own message for key in locale, without fallback; a nil t has none.
func (t *Theme) Message(locale, key string) (Message, bool) {
	if t == nil {
		return Message{}, false
	}
	m, ok := t.i18n[locale][key]
	return m, ok
}

// Keys lists, sorted, every key of the theme's strings files, in any language; nil for a nil t.
func (t *Theme) Keys() []string {
	if t == nil {
		return nil
	}
	set := map[string]bool{}
	for _, table := range t.i18n {
		for k := range table {
			set[k] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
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

// TWith is TLookup without site overrides.
func (t *Theme) TWith(extra Strings, locale, defaultLocale, key string, count ...int) string {
	return t.TLookup(nil, extra, locale, defaultLocale, key, count...)
}

// TLookup is T with the site's overrides (over) and extra consulted in each language: over, the theme and extra in
// locale, then the same three in defaultLocale, then the key. A nil t has no strings of its own (a site whose theme is
// not installed) and logs nothing.
func (t *Theme) TLookup(over, extra Strings, locale, defaultLocale, key string, count ...int) string {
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
		if m, ok := over[loc][key]; ok {
			if s, ok := m.pick(loc, n); ok {
				return withCount(s)
			}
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
