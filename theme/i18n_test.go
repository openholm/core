package theme

import (
	"slices"
	"strings"
	"testing"
)

const ukStrings = `{
  "projects.count": {"one": "{{.Count}} проєкт", "few": "{{.Count}} проєкти", "many": "{{.Count}} проєктів", "other": "{{.Count}} проєкту"},
  "home": "Головна",
  "only.uk": "Лише укр",
  "hello": "Привіт, {{.Count}}"
}`

const enStrings = `{
  "projects.count": {"one": "{{.Count}} project", "other": "{{.Count}} projects"},
  "home": "Home",
  "only.en": "English only"
}`

func i18nTheme(t *testing.T) *Theme {
	t.Helper()
	return loadWith(t, nil, map[string]string{"i18n/uk.json": ukStrings, "i18n/en.json": enStrings})
}

func TestPluralUk(t *testing.T) {
	th := i18nTheme(t)
	for n, want := range map[int]string{
		1:  "1 проєкт",
		3:  "3 проєкти",
		5:  "5 проєктів",
		11: "11 проєктів",
		21: "21 проєкт",
	} {
		if got := th.T("uk", "en", "projects.count", n); got != want {
			t.Errorf("uk %d = %q, want %q", n, got, want)
		}
	}
	if got := th.T("en", "en", "projects.count", 1); got != "1 project" {
		t.Errorf("en 1 = %q", got)
	}
	if got := th.T("en", "en", "projects.count", 2); got != "2 projects" {
		t.Errorf("en 2 = %q", got)
	}
}

func TestPluralFormMissingUsesOther(t *testing.T) {
	th := loadWith(t, nil, map[string]string{"i18n/uk.json": `{"k": {"other": "{{.Count}} шт"}}`})
	if got := th.T("uk", "uk", "k", 1); got != "1 шт" {
		t.Errorf("got %q", got)
	}
}

func TestTPlainAndCountForms(t *testing.T) {
	th := i18nTheme(t)
	if got := th.T("uk", "en", "home"); got != "Головна" {
		t.Errorf("plain = %q", got)
	}
	// A plain string with a count still substitutes {{.Count}}.
	if got := th.T("uk", "en", "hello", 7); got != "Привіт, 7" {
		t.Errorf("plain with count = %q", got)
	}
	// A plural object without a count gives its "other" form, unsubstituted.
	if got := th.T("uk", "en", "projects.count"); got != "{{.Count}} проєкту" {
		t.Errorf("object without count = %q", got)
	}
}

func TestTFallback(t *testing.T) {
	h := captureLogs(t)
	th := i18nTheme(t)
	// request locale -> site default locale -> key
	if got := th.T("uk", "en", "only.en"); got != "English only" {
		t.Errorf("default-locale fallback = %q", got)
	}
	if got := th.T("uk", "en", "nope"); got != "nope" {
		t.Errorf("key fallback = %q", got)
	}
	if got := th.T("de", "en", "home"); got != "Home" {
		t.Errorf("missing locale file = %q", got)
	}
	if got := th.T("de", "en", "projects.count", 2); got != "2 projects" {
		t.Errorf("missing locale file, plural = %q", got)
	}
	// Each fallback logs once per (locale, key): only.en/uk, nope/uk, nope/en, home/de, projects.count/de.
	n := h.n
	for i := 0; i < 3; i++ {
		th.T("uk", "en", "only.en")
		th.T("uk", "en", "nope")
		th.T("de", "en", "home")
	}
	if h.n != n {
		t.Errorf("repeat lookups logged %d more warnings, want 0", h.n-n)
	}
	if n != 5 {
		t.Errorf("warnings = %d, want 5", n)
	}
}

// A module string missing in the request language is logged as a module string, not a theme one.
func TestTWithModuleStringLog(t *testing.T) {
	h := captureLogs(t)
	th := i18nTheme(t)
	extra := Strings{"en": {"forms.send": PlainMessage("Send")}}
	if got := th.TWith(extra, "uk", "en", "forms.send"); got != "Send" {
		t.Fatalf("TWith = %q", got)
	}
	th.TWith(extra, "uk", "en", "nope.key")
	want := []string{"module string missing for locale", "theme string missing for locale", "theme string missing for locale"}
	if !slices.Equal(h.msgs, want) {
		t.Errorf("logs = %q, want %q", h.msgs, want)
	}
}

// A module string may be a plural object like a theme's: TWith picks its form by the locale's rule.
func TestTWithModulePlural(t *testing.T) {
	uk, err := ParseMessages([]byte(`{"x.n": {"one": "{{.Count}} раз", "few": "{{.Count}} рази", "many": "{{.Count}} разів", "other": "{{.Count}} раза"}}`))
	if err != nil {
		t.Fatal(err)
	}
	extra := Strings{"uk": uk}
	th := i18nTheme(t)
	for n, want := range map[int]string{1: "1 раз", 3: "3 рази", 5: "5 разів", 21: "21 раз"} {
		if got := th.TWith(extra, "uk", "en", "x.n", n); got != want {
			t.Errorf("uk %d = %q, want %q", n, got, want)
		}
	}
	if got := th.TWith(extra, "uk", "en", "x.n"); got != "{{.Count}} раза" {
		t.Errorf("no count = %q, want the other form", got)
	}
}

func TestTFallbackDoesNotMaskRequestLocale(t *testing.T) {
	h := captureLogs(t)
	th := i18nTheme(t)
	th.T("uk", "en", "home")
	th.T("en", "en", "home")
	if h.n != 0 {
		t.Errorf("found keys logged %d warnings", h.n)
	}
}

func TestTEmptyLocaleMeansDefault(t *testing.T) {
	th := i18nTheme(t)
	if got := th.T("", "uk", "home"); got != "Головна" {
		t.Errorf("got %q", got)
	}
}

func TestTNoStringsAtAll(t *testing.T) {
	captureLogs(t)
	th := loadWith(t, nil, nil)
	if got := th.T("uk", "en", "x.y"); got != "x.y" {
		t.Errorf("got %q", got)
	}
}

func TestI18nInvalidFiles(t *testing.T) {
	for name, c := range map[string]struct{ file, body, want string }{
		"bad json":       {"i18n/uk.json", `{"a":`, "i18n/uk.json"},
		"bad value type": {"i18n/uk.json", `{"a": 5}`, `"a"`},
		"bad category":   {"i18n/uk.json", `{"a": {"some": "x"}}`, `"some"`},
		"bad form value": {"i18n/uk.json", `{"a": {"one": 1}}`, `"a"`},
	} {
		_, err := loadErr(t, map[string]string{c.file: c.body})
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "i18n/uk.json") {
			t.Errorf("%s: err = %v, want it to name %s and i18n/uk.json", name, err, c.want)
		}
	}
}

func TestT(t *testing.T) {
	th := loadWith(t, nil, map[string]string{
		"i18n/en.json": `{"a": "<b>&"}`,
	})
	if got := th.T("en", "en", "a"); got != "<b>&" {
		t.Errorf("T must return plain text, got %q", got)
	}
}

func mustMsgs(t *testing.T, body string) map[string]Message {
	t.Helper()
	m, err := ParseMessages([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A site override wins over the theme and the modules in its language; one in another language does not.
func TestTLookupOverrideFirst(t *testing.T) {
	th := loadWith(t, nil, map[string]string{"i18n/en.json": `{"a": "Theme"}`})
	extra := Strings{"en": {"a": PlainMessage("Mod")}}
	if got := th.TLookup(Strings{"en": {"a": PlainMessage("Mine")}}, extra, "en", "en", "a"); got != "Mine" {
		t.Errorf("override = %q, want Mine", got)
	}
	if got := th.TLookup(Strings{"uk": {"a": PlainMessage("Моє")}}, extra, "en", "en", "a"); got != "Theme" {
		t.Errorf("uk override on an en request = %q, want Theme", got)
	}
}

// The default language's override comes only after the theme and modules have nothing in the request language.
func TestTLookupOverrideDefaultAfterLocale(t *testing.T) {
	captureLogs(t)
	over := Strings{"en": {"a": PlainMessage("Mine")}}
	th := loadWith(t, nil, map[string]string{"i18n/uk.json": `{"a": "Тема"}`})
	if got := th.TLookup(over, nil, "uk", "en", "a"); got != "Тема" {
		t.Errorf("uk request = %q, want the theme's uk text", got)
	}
	bare := loadWith(t, nil, map[string]string{"i18n/uk.json": `{"b": "x"}`})
	if got := bare.TLookup(over, nil, "uk", "en", "a"); got != "Mine" {
		t.Errorf("fallback = %q, want the en override", got)
	}
}

func TestTLookupOverridePlural(t *testing.T) {
	over := Strings{"uk": mustMsgs(t, `{"n": {"one": "{{.Count}} файл", "few": "{{.Count}} файли", "many": "{{.Count}} файлів", "other": "{{.Count}} файла"}}`)}
	th := i18nTheme(t)
	if got := th.TLookup(over, nil, "uk", "en", "n", 3); got != "3 файли" {
		t.Errorf("got %q", got)
	}
}

func TestTLookupNilTheme(t *testing.T) {
	var th *Theme
	if got := th.TLookup(Strings{"en": {"a": PlainMessage("Mine")}}, nil, "en", "en", "a"); got != "Mine" {
		t.Errorf("got %q", got)
	}
	if got := th.TLookup(nil, nil, "en", "en", "a"); got != "a" {
		t.Errorf("nothing = %q", got)
	}
}

func TestMessageJSON(t *testing.T) {
	for _, raw := range []string{`"x"`, `{"one":"a","other":"b"}`} {
		m, err := ParseMessage([]byte(raw))
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		out, err := m.MarshalJSON()
		if err != nil || string(out) != raw {
			t.Errorf("%s round trip = %s, %v", raw, out, err)
		}
		if m.Plural() != strings.HasPrefix(raw, "{") {
			t.Errorf("%s Plural = %v", raw, m.Plural())
		}
	}
	if m, _ := ParseMessage([]byte(`{"one":"a"}`)); m.HasOther() {
		t.Error("HasOther true without other")
	}
	if _, err := ParseMessage([]byte(`{"lots":"x"}`)); err == nil {
		t.Error("unknown category accepted")
	}
}

func TestThemeKeysAndMessage(t *testing.T) {
	th := i18nTheme(t)
	if got := th.Keys(); !slices.Equal(got, []string{"hello", "home", "only.en", "only.uk", "projects.count"}) {
		t.Errorf("Keys = %q", got)
	}
	if m, ok := th.Message("uk", "home"); !ok || m.Plural() {
		t.Errorf("Message uk home = %v %v", m, ok)
	}
	if _, ok := th.Message("uk", "only.en"); ok {
		t.Error("Message falls back")
	}
	var nilTh *Theme
	if _, ok := nilTh.Message("en", "x"); ok || nilTh.Keys() != nil {
		t.Error("nil theme has messages")
	}
}
