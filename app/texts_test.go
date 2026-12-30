package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"openholm.com/core/adminapi"
	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/texts"
)

// textsApp is textMod on textTheme with a site in en (default) and uk.
func textsApp(t *testing.T) (*App, int64) {
	t.Helper()
	a, _, _ := newApp(t, textMod(), textTheme(t))
	s := createSite(t, a, "t.localhost", "ft")
	if err := a.AddLocale(context.Background(), s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	return a, s.ID
}

func mustPut(t *testing.T, a *App, siteID int64, in ...adminapi.StringIn) {
	t.Helper()
	if err := a.putStrings(context.Background(), siteID, in, 0); err != nil {
		t.Fatal(err)
	}
}

func str(locale, key, text string) adminapi.StringIn {
	return adminapi.StringIn{Locale: locale, Key: key, Text: json.RawMessage(text)}
}

func wantBody(t *testing.T, a *App, host, path, want string) {
	t.Helper()
	if rec := get(a, host, path); rec.Code != 200 || rec.Body.String() != want {
		t.Errorf("%s = %d %q, want %q", path, rec.Code, rec.Body.String(), want)
	}
}

// An override changes the text of its site and language only, in templates and in module.Text; reset brings the
// module's text back. Each page is asked for before the save, so a stale cached copy would show.
func TestOverrideOnPage(t *testing.T) {
	a, id := textsApp(t)
	wantBody(t, a, "t.localhost", "/view", "Module title|Send|Only in English|forms.none")
	wantBody(t, a, "t.localhost", "/text", "Module title|Send|Only in English|forms.none")
	wantBody(t, a, "t.localhost", "/uk/view", "Тема|Надіслати|Only in English|forms.none")
	mustPut(t, a, id, str("en", "forms.send", `"Go"`))
	wantBody(t, a, "t.localhost", "/view", "Module title|Go|Only in English|forms.none")
	wantBody(t, a, "t.localhost", "/text", "Module title|Go|Only in English|forms.none")
	wantBody(t, a, "t.localhost", "/uk/view", "Тема|Надіслати|Only in English|forms.none")
	createSite(t, a, "o.localhost", "ft")
	wantBody(t, a, "o.localhost", "/view", "Module title|Send|Only in English|forms.none")
	mustPut(t, a, id, str("en", "forms.send", `""`))
	wantBody(t, a, "t.localhost", "/view", "Module title|Send|Only in English|forms.none")
}

// A key the uk files lack can be filled for uk; a theme key can be overridden too.
func TestOverrideFillsMissingLanguage(t *testing.T) {
	a, id := textsApp(t)
	mustPut(t, a, id, str("uk", "forms.only_en", `"Лише англійською"`), str("uk", "forms.title", `"Моя назва"`))
	wantBody(t, a, "t.localhost", "/uk/view", "Моя назва|Надіслати|Лише англійською|forms.none")
	wantBody(t, a, "t.localhost", "/view", "Module title|Send|Only in English|forms.none")
}

func TestOverrideErrorPage(t *testing.T) {
	a, s := newErrApp(t, errTheme(t, nil))
	wantThemePage(t, get(a, "e.localhost", "/fail"), "It broke")
	mustPut(t, a, s.ID, str("en", "500.title", `"Oops"`))
	wantThemePage(t, get(a, "e.localhost", "/fail"), "Oops")
}

func TestOverridePreviewBar(t *testing.T) {
	e := newPreviewEnv(t, false)
	mustPut(t, e.a, e.s1.ID, str("en", "preview.bar.draft", `"Draft until {expiresAt}."`))
	body := previewBody(t, e, shareBy(t, e, "n1", 0, false))
	if !strings.Contains(body, "Draft until 2026-11-19 10:00.") {
		t.Errorf("no override in the guest bar:\n%s", body)
	}
}

// tableKey finds key in the table.
func tableKey(t *testing.T, out adminapi.StringsOut, key string) adminapi.StringKeyOut {
	t.Helper()
	for _, k := range out.Keys {
		if k.Key == key {
			return k
		}
	}
	t.Fatalf("no key %q in %+v", key, out.Keys)
	return adminapi.StringKeyOut{}
}

func table(t *testing.T, a *App, id int64) adminapi.StringsOut {
	t.Helper()
	out, err := a.stringsTable(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestStringsTable(t *testing.T) {
	th2 := testTheme(t, "ft2", map[string]string{"i18n/en.json": `{"other.key": "Other"}`})
	plural := regMod{"counts", func(r module.Registrar) {
		r.PublicStrings(fstest.MapFS{"en.json": {Data: []byte(`{"counts.n": {"one": "{{.Count}} item", "other": "{{.Count}} items"}}`)}})
	}}
	a, _, _ := newApp(t, textMod(), plural, textTheme(t), th2)
	s := createSite(t, a, "t.localhost", "ft")
	ctx := context.Background()
	if err := a.AddLocale(ctx, s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	mustPut(t, a, s.ID, str("uk", "forms.send", `"Відправити"`), str("en", "counts.n", `{"one":"{{.Count}} thing","other":"{{.Count}} things"}`))

	out := table(t, a, s.ID)
	if out.Theme == "" || strings.Join(out.Locales, ",") != "en,uk" {
		t.Errorf("theme %q locales %v", out.Theme, out.Locales)
	}
	// A key the theme and a module both have belongs to the theme; its en default is the module's.
	title := tableKey(t, out, "forms.title")
	if title.Source != "theme" || string(title.Langs["en"].Default) != `"Module title"` || title.Langs["en"].Missing ||
		string(title.Langs["uk"].Default) != `"Тема"` {
		t.Errorf("forms.title = %+v", title)
	}
	only := tableKey(t, out, "forms.only_en")
	if only.Source != "module" || only.Module != "forms" || !only.Langs["uk"].Missing || only.Langs["uk"].From != "en" ||
		string(only.Langs["uk"].Default) != `"Only in English"` || only.Langs["en"].From != "" {
		t.Errorf("forms.only_en = %+v", only)
	}
	send := tableKey(t, out, "forms.send")
	if string(send.Langs["uk"].Override) != `"Відправити"` || send.Langs["uk"].UpdatedAt == "" || send.Langs["en"].Override != nil {
		t.Errorf("forms.send = %+v", send)
	}
	n := tableKey(t, out, "counts.n")
	if !n.Plural || n.Module != "counts" {
		t.Errorf("counts.n = %+v", n)
	}
	if bar := tableKey(t, out, "preview.bar.draft"); bar.Source != "core" {
		t.Errorf("preview.bar.draft = %+v", bar)
	}
	// Order: theme keys, then modules by id, then the core.
	var order []string
	for _, k := range out.Keys {
		if len(order) == 0 || order[len(order)-1] != k.Source+k.Module {
			order = append(order, k.Source+k.Module)
		}
	}
	if strings.Join(order, ",") != "theme,modulecounts,moduleforms,core" {
		t.Errorf("groups = %v", order)
	}

	// A new language: every key is missing there, defaults from en.
	if err := a.AddLocale(ctx, s.ID, "de"); err != nil {
		t.Fatal(err)
	}
	if de := tableKey(t, table(t, a, s.ID), "forms.send").Langs["de"]; !de.Missing || de.From != "en" || string(de.Default) != `"Send"` {
		t.Errorf("de = %+v", de)
	}

	// The module switched off: its overridden keys are unused; the others go.
	if err := a.SetModule(ctx, s.ID, "counts", false, 0); err != nil {
		t.Fatal(err)
	}
	out = table(t, a, s.ID)
	if n := tableKey(t, out, "counts.n"); n.Source != "unused" || n.Langs["en"].Default != nil || string(n.Langs["en"].Override) == "" {
		t.Errorf("counts.n after switch off = %+v", n)
	}
	if last := out.Keys[len(out.Keys)-1]; last.Source != "unused" {
		t.Errorf("last key %+v, want the unused group last", last)
	}

	// A theme switch keeps the overrides; a theme-only key of the old theme with an override is unused.
	mustPut(t, a, s.ID, str("uk", "forms.title", `"Мій"`))
	if err := a.SwitchTheme(ctx, s.ID, "ft2", nil, 0); err != nil {
		t.Fatal(err)
	}
	out = table(t, a, s.ID)
	if k := tableKey(t, out, "other.key"); k.Source != "theme" {
		t.Errorf("other.key = %+v", k)
	}
	if k := tableKey(t, out, "forms.title"); k.Source != "module" || string(k.Langs["uk"].Override) != `"Мій"` {
		t.Errorf("forms.title after the switch = %+v", k)
	}
}

func TestPutStringsRefusals(t *testing.T) {
	counts := regMod{"counts", func(r module.Registrar) {
		r.PublicStrings(fstest.MapFS{"en.json": {Data: []byte(`{"counts.n": {"one": "{{.Count}} item", "other": "{{.Count}} items"}}`)}})
	}}
	a, _, _ := newApp(t, textMod(), counts, textTheme(t))
	id := createSite(t, a, "t.localhost", "ft").ID
	for _, l := range []string{"uk", "pl"} {
		if err := a.AddLocale(context.Background(), id, l); err != nil {
			t.Fatal(err)
		}
	}
	// An override of a key nobody has any more: only its removal is accepted.
	if err := a.texts.Put(context.Background(), id, []texts.Change{{Locale: "en", Key: "gone.key", Value: json.RawMessage(`"x"`)}}, 0); err != nil {
		t.Fatal(err)
	}
	long := `"` + strings.Repeat("я", 1001) + `"`
	in := []adminapi.StringIn{
		str("en", "forms.send", `"Fine"`),                   // 0 valid
		str("de", "forms.send", `"Senden"`),                 // 1 locale
		str("en", "nope.key", `"x"`),                        // 2 key
		str("en", "gone.key", `"y"`),                        // 3 text: unused
		str("en", "forms.title", `{"one":"a","other":"b"}`), // 4 text: plural for a plain key
		str("en", "counts.n", `{"lots":"x","other":"y"}`),   // 5 text: category
		str("uk", "counts.n", `{"one":"x"}`),                // 6 text: no other
		str("uk", "forms.only_en", long),                    // 7 text: too long
		str("en", "forms.send", `"Again"`),                  // 8 key: twice
		str("uk", "forms.title", `5`),                       // 9 text: not a string or object
		str("pl", "counts.n", `"plain"`),                    // 10 text: plain for a plural key
	}
	err := a.putStrings(context.Background(), id, in, 0)
	var ve module.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want a ValidationError", err)
	}
	got := map[string]bool{}
	for _, f := range ve.Errors {
		got[f.Pointer] = true
	}
	for _, p := range []string{"/strings/1/locale", "/strings/2/key", "/strings/3/text", "/strings/4/text", "/strings/5/text",
		"/strings/6/text", "/strings/7/text", "/strings/8/key", "/strings/9/text", "/strings/10/text"} {
		if !got[p] {
			t.Errorf("no error at %s in %+v", p, ve.Errors)
		}
	}
	if got["/strings/0/text"] || got["/strings/0/key"] || got["/strings/0/locale"] {
		t.Errorf("valid entry refused: %+v", ve.Errors)
	}
	if k := tableKey(t, table(t, a, id), "forms.send"); k.Langs["en"].Override != nil {
		t.Errorf("a refused save wrote %s", k.Langs["en"].Override)
	}
	// Removing the unused one is fine; a plural key takes a plural object.
	mustPut(t, a, id, str("en", "gone.key", `""`))
	for _, k := range table(t, a, id).Keys {
		if k.Key == "gone.key" {
			t.Errorf("gone.key still listed: %+v", k)
		}
	}
}

// A drop while a load of the same site runs: the load's rows are not kept, the next lookup reads again.
func TestOverridesCacheDrop(t *testing.T) {
	a, id := textsApp(t)
	ctx := context.Background()
	mustPut(t, a, id, str("en", "forms.send", `"Old"`))
	real := a.textCache.load
	once := true
	a.textCache.load = func(ctx context.Context, siteID int64) ([]texts.Row, error) {
		rows, err := real(ctx, siteID)
		if once {
			once = false
			// Another save lands between this read and its store into the cache.
			mustPut(t, a, id, str("en", "forms.send", `"New"`))
		}
		return rows, err
	}
	a.textCache.drop(id)
	if got := a.overrides(ctx, id)["en"]["forms.send"]; got.Text() != "Old" {
		t.Fatalf("first lookup = %q, want the rows it read", got.Text())
	}
	if got := a.overrides(ctx, id)["en"]["forms.send"]; got.Text() != "New" {
		t.Errorf("second lookup = %q, want New: the stale load was kept", got.Text())
	}
}

// A flush of the change log (a missed event, a stalled copy, a CLI write) drops the overrides kept in memory too.
func TestDropLocalCachesDropsTexts(t *testing.T) {
	a, id := textsApp(t)
	ctx := context.Background()
	mustPut(t, a, id, str("en", "forms.send", `"Old"`))
	if got := a.overrides(ctx, id)["en"]["forms.send"]; got.Text() != "Old" {
		t.Fatalf("lookup = %q", got.Text())
	}
	// Another copy saved, and its event never reached this one.
	if err := a.texts.Put(ctx, id, []texts.Change{{Locale: "en", Key: "forms.send", Value: json.RawMessage(`"New"`)}}, 0); err != nil {
		t.Fatal(err)
	}
	a.dropLocalCaches()
	if got := a.overrides(ctx, id)["en"]["forms.send"]; got.Text() != "New" {
		t.Errorf("after a flush = %q, want New", got.Text())
	}
}

// pluralApp is textMod plus a module with a plural key, on textTheme, in en and uk.
func pluralApp(t *testing.T) (*App, int64) {
	t.Helper()
	counts := regMod{"counts", func(r module.Registrar) {
		r.PublicStrings(fstest.MapFS{
			"en.json": {Data: []byte(`{"counts.n": {"one": "{{.Count}} item", "other": "{{.Count}} items"}}`)},
			"uk.json": {Data: []byte(`{"counts.n": {"one": "{{.Count}} річ", "few": "{{.Count}} речі", "many": "{{.Count}} речей", "other": "{{.Count}} речі"}}`)},
		})
	}}
	a, _, _ := newApp(t, textMod(), counts, textTheme(t))
	id := createSite(t, a, "t.localhost", "ft").ID
	if err := a.AddLocale(context.Background(), id, "uk"); err != nil {
		t.Fatal(err)
	}
	return a, id
}

// A plural override needs every form a whole count can pick in its language, none empty: a missing "few" would
// print the override's "other" for 3.
func TestPutStringsPluralForms(t *testing.T) {
	a, id := pluralApp(t)
	for _, text := range []string{`{"other":"{{.Count}} штук"}`, `{"one":"a","few":"b","many":"","other":"d"}`, `{"one":"a","few":"b","many":null,"other":"d"}`} {
		err := a.putStrings(context.Background(), id, []adminapi.StringIn{str("uk", "counts.n", text)}, 0)
		var ve module.ValidationError
		if !errors.As(err, &ve) || len(ve.Errors) != 1 || ve.Errors[0].Pointer != "/strings/0/text" {
			t.Errorf("%s: err = %v, want a refusal at the text", text, err)
		}
	}
	mustPut(t, a, id, str("uk", "counts.n", `{"one":"{{.Count}} штука","few":"{{.Count}} штуки","many":"{{.Count}} штук","other":"{{.Count}} штуки"}`),
		str("en", "counts.n", `{"one":"{{.Count}} thing","other":"{{.Count}} things"}`))
}

// A language without its own text shows the default language's override, as the page does.
func TestStringsTableDefaultFromDefaultOverride(t *testing.T) {
	a, id := textsApp(t)
	mustPut(t, a, id, str("en", "forms.only_en", `"Mine"`))
	uk := tableKey(t, table(t, a, id), "forms.only_en").Langs["uk"]
	if string(uk.Default) != `"Mine"` || uk.From != "en" || !uk.Missing {
		t.Errorf("uk = %+v, want the en override as default", uk)
	}
}

// Rows of a language the site no longer has are not shown, and do not make a key unused.
func TestStringsTableSkipsRemovedLanguage(t *testing.T) {
	a, id := textsApp(t)
	if err := a.texts.Put(context.Background(), id, []texts.Change{{Locale: "de", Key: "gone.key", Value: json.RawMessage(`"x"`)},
		{Locale: "de", Key: "forms.send", Value: json.RawMessage(`"Senden"`)}}, 0); err != nil {
		t.Fatal(err)
	}
	out := table(t, a, id)
	for _, k := range out.Keys {
		if k.Key == "gone.key" {
			t.Errorf("gone.key listed: %+v", k)
		}
		if _, ok := k.Langs["de"]; ok {
			t.Errorf("%s has a de row", k.Key)
		}
	}
	if k := tableKey(t, out, "forms.send"); k.Source != "module" {
		t.Errorf("forms.send = %+v", k)
	}
}

// The table for one language: only that language's rows; an unknown language is refused.
func TestStringsTableOneLocale(t *testing.T) {
	a, id := textsApp(t)
	out, err := a.stringsTableFor(context.Background(), id, "uk")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(out.Locales, ",") != "uk" {
		t.Errorf("locales = %v", out.Locales)
	}
	if k := tableKey(t, out, "forms.send"); len(k.Langs) != 1 || string(k.Langs["uk"].Default) != `"Надіслати"` {
		t.Errorf("forms.send = %+v", k)
	}
	if _, err := a.stringsTableFor(context.Background(), id, "de"); !errors.Is(err, errUnknownLocale) {
		t.Errorf("de: err = %v, want errUnknownLocale", err)
	}
}

func TestStringsOfATest(t *testing.T) {
	one := testTheme(t, "a", map[string]string{"i18n/en.json": `{"shared.key": "A shared", "shared.n": "A count",
		"shared.en": "A en"}`})
	two := testTheme(t, "b", map[string]string{"i18n/en.json": `{"b.only": "B only", "shared.key": "B shared",
		"forms.send": "B send", "shared.n": {"one": "{{.Count}} b", "other": "{{.Count}} bs"},
		"b.n": {"one": "{{.Count}} x", "other": "{{.Count}} xs"}}`,
		"i18n/uk.json": `{"shared.en": "B uk", "forms.only_en": "B uk", "b.only": "B uk only"}`})
	a, _, _ := newApp(t, textMod(), one, two)
	s := createSite(t, a, "t.localhost", "a")
	ctx := context.Background()
	if err := a.AddLocale(ctx, s.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	save := str("en", "b.only", `"Mine"`)
	if err := a.putStrings(ctx, s.ID, []adminapi.StringIn{save}, 0); err == nil {
		t.Fatal("saved a key of a theme the site does not use")
	}
	if err := a.SaveThemeTest(ctx, s.ID, "x", []site.Arm{{Theme: "b", Share: 10}}, 0); err != nil {
		t.Fatal(err)
	}
	out := table(t, a, s.ID)
	for _, c := range []struct {
		key, source, def string
		plural           bool
	}{
		{"b.only", "theme", `"B only"`, false},
		{"b.n", "theme", `{"one":"{{.Count}} x","other":"{{.Count}} xs"}`, true},
		{"shared.key", "theme", `"A shared"`, false},
		{"shared.n", "theme", `"A count"`, false},
		{"forms.send", "module", `"Send"`, false},
	} {
		k := tableKey(t, out, c.key)
		if l := k.Langs["en"]; k.Source != c.source || k.Plural != c.plural || string(l.Default) != c.def || l.Missing {
			t.Errorf("%s = %s, plural %v, default %s, missing %v", c.key, k.Source, k.Plural, l.Default, l.Missing)
		}
	}
	// Another theme's translation is not what the current theme's visitors see: they get the default language's text.
	for key, def := range map[string]string{"shared.en": `"A en"`, "forms.only_en": `"Only in English"`} {
		if l := tableKey(t, out, key).Langs["uk"]; string(l.Default) != def || l.From != "en" || !l.Missing {
			t.Errorf("%s uk = default %s from %q, missing %v", key, l.Default, l.From, l.Missing)
		}
	}
	if l := tableKey(t, out, "b.only").Langs["uk"]; string(l.Default) != `"B uk only"` || l.Missing {
		t.Errorf("b.only uk = default %s, missing %v", l.Default, l.Missing)
	}
	mustPut(t, a, s.ID, save)
	if got := string(tableKey(t, table(t, a, s.ID), "b.only").Langs["en"].Override); got != `"Mine"` {
		t.Errorf("override = %s", got)
	}
}
