package catalog

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

const moduleDoc = `---
fits: [contact-form, lead-capture, booking-request, feedback]
industries: [any]
setup: S
---
## For the client
One or two sentences in plain words: what the client's site gets. The owner lifts this into the client's document.

## Gives
- What editors get in the admin and what visitors get on the site, in plain words.

## Limits
- What it does not do, stated plainly ("no payments", "no multi-step forms").

## Extension points
- ` + "`forms.submitted` event (S): send each message to a CRM." + `
- Template override ` + "`forms/form.html`" + ` in the theme (S): another form layout.
`

const themeDoc = `---
fits: [app-landing, product-site, legal-pages]
industries: [software]
character: strict, graphite and paper, Geist, light/dark switch
setup: S
---
## For the client
A calm, strict site for a software product.
## Gives
- Light and dark switch, landing blocks.
## Customisation
- Accent colours and icon colour in settings; new layouts need code.
## Limits
- No multi-language switcher styling.
## Extension points
- none
`

func TestParseModuleOK(t *testing.T) {
	d, problems := Parse([]byte(moduleDoc), KindModule)
	if len(problems) != 0 {
		t.Fatalf("problems: %v", problems)
	}
	wantFits := []string{"contact-form", "lead-capture", "booking-request", "feedback"}
	if !reflect.DeepEqual(d.Fits, wantFits) {
		t.Errorf("Fits = %v", d.Fits)
	}
	if !reflect.DeepEqual(d.Industries, []string{"any"}) {
		t.Errorf("Industries = %v", d.Industries)
	}
	if d.Setup != "S" || d.Character != "" || d.Internal {
		t.Errorf("Setup=%q Character=%q Internal=%v", d.Setup, d.Character, d.Internal)
	}
	if len(d.Sections) != 4 || d.Sections[0].Heading != "For the client" || d.Sections[3].Heading != "Extension points" {
		t.Errorf("Sections = %+v", d.Sections)
	}
	if len(d.Extensions) != 2 {
		t.Fatalf("Extensions = %+v", d.Extensions)
	}
	first := d.Extensions[0]
	if first.Mechanism != "`forms.submitted` event" || first.Size != "S" || first.Text != "send each message to a CRM." {
		t.Errorf("first extension = %+v", first)
	}
	if d.Extensions[1].Mechanism != "Template override `forms/form.html` in the theme" {
		t.Errorf("second extension = %+v", d.Extensions[1])
	}
}

func TestParseThemeOK(t *testing.T) {
	d, problems := Parse([]byte(themeDoc), KindTheme)
	if len(problems) != 0 {
		t.Fatalf("problems: %v", problems)
	}
	if d.Character != "strict, graphite and paper, Geist, light/dark switch" {
		t.Errorf("Character = %q", d.Character)
	}
	if len(d.Sections) != 5 {
		t.Errorf("Sections = %+v", d.Sections)
	}
}

func TestParseCRLF(t *testing.T) {
	lf, p1 := Parse([]byte(moduleDoc), KindModule)
	crlf, p2 := Parse([]byte(strings.ReplaceAll(moduleDoc, "\n", "\r\n")), KindModule)
	if len(p1) != 0 || len(p2) != 0 {
		t.Fatalf("problems: %v %v", p1, p2)
	}
	if !reflect.DeepEqual(lf, crlf) {
		t.Errorf("CRLF doc differs:\n%+v\n%+v", lf, crlf)
	}
}

func TestParseNone(t *testing.T) {
	src := strings.Replace(moduleDoc, strings.SplitN(moduleDoc, "## Extension points\n", 2)[1], "- none\n", 1)
	d, problems := Parse([]byte(src), KindModule)
	if len(problems) != 0 {
		t.Fatalf("problems: %v", problems)
	}
	if len(d.Extensions) != 0 {
		t.Errorf("Extensions = %+v", d.Extensions)
	}
	// JSON consumers get [] for "- none", not null.
	out, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"extensions":[]`) {
		t.Errorf("extensions not [] in JSON: %s", out)
	}
}

// Front matter problems name lines of the file, not of the YAML inside the --- lines.
func TestParseFrontMatterLines(t *testing.T) {
	tests := []struct{ name, src, want string }{
		// "setup: S" is line 4 of moduleDoc, so "price" lands on line 5.
		{"unknown key", moduleWith(t, "setup: S", "setup: S\nprice: 100"), "front matter: line 5: field price not found"},
		{"wrong type", moduleWith(t, "setup: S", "setup: [S]"), "front matter: line 4: "},
		{"syntax error", moduleWith(t, "setup: S", "\tsetup: S"), "front matter: line 4: "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Parse([]byte(tc.src), KindModule)
			if !strings.Contains(strings.Join(problems, "\n"), tc.want) {
				t.Errorf("want %q in %v", tc.want, problems)
			}
		})
	}
}

// moduleWith returns the module example with one exact substring replaced.
func moduleWith(t *testing.T, old, repl string) string {
	t.Helper()
	if !strings.Contains(moduleDoc, old) {
		t.Fatalf("fixture lacks %q", old)
	}
	return strings.Replace(moduleDoc, old, repl, 1)
}

func TestParseProblems(t *testing.T) {
	tests := []struct {
		name string
		kind Kind
		src  string
		want string
	}{
		{"no front matter", KindModule, "## For the client\ntext\n", "front matter: missing"},
		{"front matter not closed", KindModule, "---\nfits: [a]\n", "front matter: not closed"},
		{"unknown key", KindModule, moduleWith(t, "setup: S", "setup: S\nprice: 100"), "price"},
		{"bad setup", KindModule, moduleWith(t, "setup: S", "setup: XL"), "setup"},
		{"empty fits", KindModule, moduleWith(t, "fits: [contact-form, lead-capture, booking-request, feedback]", "fits: []"), "fits: must not be empty"},
		{"fits not kebab", KindModule, moduleWith(t, "fits: [contact-form, lead-capture, booking-request, feedback]", "fits: [Contact Form]"), "Contact Form"},
		{"industries not kebab", KindModule, moduleWith(t, "industries: [any]", "industries: [Retail Shops]"), "Retail Shops"},
		{"module with character", KindModule, moduleWith(t, "setup: S", "character: calm\nsetup: S"), "character"},
		{"theme without character", KindTheme, strings.Replace(themeDoc, "character: strict, graphite and paper, Geist, light/dark switch\n", "", 1), "character"},
		{"theme without customisation", KindTheme, strings.Replace(themeDoc, "## Customisation\n- Accent colours and icon colour in settings; new layouts need code.\n", "", 1), "Customisation"},
		{"wrong heading case", KindModule, moduleWith(t, "## Extension points", "## Extension Points"), "Extension points"},
		{"empty section", KindModule, moduleWith(t, "## Limits\n- What it does not do, stated plainly (\"no payments\", \"no multi-step forms\").\n", "## Limits\n"), "Limits"},
		{"extension without backticks", KindModule, moduleWith(t, "- `forms.submitted` event (S)", "- forms.submitted event (S)"), "line 16"},
		{"extension without size", KindModule, moduleWith(t, "event (S):", "event:"), "line 16"},
		{"none plus another line", KindModule, moduleWith(t, "- `forms.submitted` event (S): send each message to a CRM.", "- none\n- `forms.submitted` event (S): send each message to a CRM."), "none"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Parse([]byte(tc.src), tc.kind)
			if len(problems) == 0 {
				t.Fatal("no problems reported")
			}
			if !strings.Contains(strings.Join(problems, "\n"), tc.want) {
				t.Errorf("want substring %q in %v", tc.want, problems)
			}
			for _, p := range problems {
				if !strings.HasPrefix(p, "line ") && !strings.HasPrefix(p, "front matter: ") {
					t.Errorf("problem without position prefix: %q", p)
				}
			}
		})
	}
}

func TestParseAllProblemsAtOnce(t *testing.T) {
	src := moduleWith(t, "setup: S", "setup: XL")
	src = strings.Replace(src, "fits: [contact-form, lead-capture, booking-request, feedback]", "fits: [Contact Form]", 1)
	src = strings.Replace(src, "- `forms.submitted` event (S)", "- forms.submitted event (S)", 1)
	_, problems := Parse([]byte(src), KindModule)
	if len(problems) != 3 {
		t.Errorf("want 3 problems, got %d: %v", len(problems), problems)
	}
}

// The two examples in docs/ai-md.md are valid ai.md files.
func TestDocExamplesParse(t *testing.T) {
	raw, err := os.ReadFile("../docs/ai-md.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, c := range []struct {
		heading string
		kind    Kind
	}{{"## Example: a module", KindModule}, {"## Example: a theme", KindTheme}} {
		i := strings.Index(text, c.heading)
		if i < 0 {
			t.Fatalf("no %q", c.heading)
		}
		rest := text[i:]
		start := strings.Index(rest, "```markdown\n")
		if start < 0 {
			t.Fatalf("%s: no markdown block", c.heading)
		}
		body := rest[start+len("```markdown\n"):]
		end := strings.Index(body, "\n```\n")
		if end < 0 {
			t.Fatalf("%s: block not closed", c.heading)
		}
		if _, problems := Parse([]byte(body[:end+1]), c.kind); len(problems) > 0 {
			t.Errorf("%s: %v", c.heading, problems)
		}
	}
}
