package theme

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tryLoad writes the basic theme plus extra into a temp dir and loads it.
func tryLoad(t *testing.T, extra map[string]string) (*Theme, error) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "basic")
	files := map[string]string{"theme.json": `{"id":"basic","name":"Basic","version":"0.1.0"}`}
	for name, body := range extra {
		files[name] = body
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return Load(dir, nil, nil, nil, nil)
}

func TestStartersSortedByID(t *testing.T) {
	th, err := tryLoad(t, map[string]string{
		"starters/landing.json": `{"label":"Landing page","type":"pages.page","blocks":[{"type":"hero","data":{"title":"T"}}]}`,
		"starters/about.json":   `{"label":"About","type":"pages.page","blocks":[]}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := th.Starters()
	if len(got) != 2 || got[0].ID != "about" || got[1].ID != "landing" {
		t.Fatalf("starters = %+v", got)
	}
	l := got[1]
	if l.Label != "Landing page" || l.Type != "pages.page" {
		t.Errorf("landing = %+v", l)
	}
	var bs []struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(l.Blocks, &bs); err != nil || len(bs) != 1 || bs[0].Type != "hero" {
		t.Errorf("blocks = %s (%v)", l.Blocks, err)
	}
}

func TestStartersNone(t *testing.T) {
	th, err := tryLoad(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := th.Starters(); len(got) != 0 {
		t.Fatalf("starters = %+v", got)
	}
}

func TestStarterErrors(t *testing.T) {
	for name, tc := range map[string]struct{ file, body, want string }{
		"bad json":  {"starters/a.json", `{`, `starter "a"`},
		"no type":   {"starters/a.json", `{"label":"A","blocks":[]}`, `starter "a": no content type`},
		"no label":  {"starters/a.json", `{"type":"pages.page","blocks":[]}`, `starter "a": no label`},
		"not array": {"starters/a.json", `{"label":"A","type":"pages.page","blocks":{}}`, `starter "a": blocks must be an array`},
		"no type 2": {"starters/a.json", `{"label":"A","type":"pages.page","blocks":[{"data":{}}]}`, `starter "a": block 0 has no type`},
		"bad id":    {"starters/Bad.json", `{"label":"A","type":"pages.page","blocks":[]}`, `starter "Bad": invalid id`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := tryLoad(t, map[string]string{tc.file: tc.body})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestThemeBlocksDeclared(t *testing.T) {
	th, err := tryLoad(t, map[string]string{
		"blocks/pricing.schema.json": `{"label":"Pricing","icon":"tag","group":"sections","schema":{"type":"object","properties":{"plans":{"type":"array"}}}}`,
		"blocks/pricing.html":        `{{define "block/pricing"}}<p>pricing</p>{{end}}`,
		"blocks/faq.schema.json":     `{"schema":{"type":"object"}}`,
		"blocks/faq.html":            `{{define "block/faq"}}<p>faq</p>{{end}}`,
		// A template alone overrides a module block: not a theme block.
		"blocks/hero.html": `{{define "block/hero"}}<p>hero</p>{{end}}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := th.Blocks()
	if len(got) != 2 || got[0].Type != "faq" || got[1].Type != "pricing" {
		t.Fatalf("blocks = %+v", got)
	}
	if got[0].Label != "faq" || got[1].Label != "Pricing" {
		t.Errorf("labels = %q, %q (an empty label is the type)", got[0].Label, got[1].Label)
	}
	if got[1].Icon != "tag" || got[1].Group != "sections" || got[0].Icon != "" || got[0].Group != "" {
		t.Errorf("icon/group = %q/%q, %q/%q; want faq none, pricing tag/sections", got[0].Icon, got[0].Group, got[1].Icon, got[1].Group)
	}
	if !strings.Contains(string(got[1].Schema), `"plans"`) {
		t.Errorf("schema = %s", got[1].Schema)
	}
}

func TestThemeBlockErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"no template": {map[string]string{"blocks/pricing.schema.json": `{"schema":{"type":"object"}}`},
			`theme block "pricing": no template "block/pricing"`},
		"bad json": {map[string]string{"blocks/pricing.schema.json": `{`, "blocks/pricing.html": `{{define "block/pricing"}}x{{end}}`},
			`theme block "pricing"`},
		"no schema": {map[string]string{"blocks/pricing.schema.json": `{"label":"P"}`, "blocks/pricing.html": `{{define "block/pricing"}}x{{end}}`},
			`theme block "pricing": schema must be a JSON object`},
		"bad name": {map[string]string{"blocks/Pricing.schema.json": `{"schema":{"type":"object"}}`, "blocks/p.html": `{{define "block/Pricing"}}x{{end}}`},
			`theme block "Pricing": invalid type name`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := tryLoad(t, tc.files)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestSettingsGroupID(t *testing.T) {
	for id, want := range map[string]string{"default": "theme_default", "my-theme": "theme_my_theme", "a_b": "theme_a_b"} {
		if got := SettingsGroup(id); got != want {
			t.Errorf("SettingsGroup(%q) = %q, want %q", id, got, want)
		}
	}
	if !IsSettingsGroup("theme_default") || IsSettingsGroup("general") {
		t.Error("IsSettingsGroup")
	}
}
