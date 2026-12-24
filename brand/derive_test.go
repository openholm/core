package brand

import (
	"encoding/json"
	"flag"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the shared derivation vectors file")

var accents = []string{"#0a6f78", "#1d3557", "#ffd600", "#e63946", "#000000", "#ffffff", "#808080", "#7c3aed"}

func TestDeriveNothing(t *testing.T) {
	if _, ok := Derive("", ""); ok {
		t.Fatal("Derive of nothing must report false")
	}
}

func TestDeriveContrast(t *testing.T) {
	lightBg := []string{"#ffffff", "#f6f6f4", "#efefec"}
	darkBg := []string{"#101113", "#17181b", "#1e2024"}
	for _, a := range accents {
		tok, ok := Derive(a, "")
		if !ok {
			t.Fatalf("%s: nothing derived", a)
		}
		for _, bg := range append(lightBg, tok.Light["accent-soft"]) {
			if c := contrastHex(tok.Light["accent"], bg); c < 4.5 {
				t.Errorf("%s: light accent %s on %s has contrast %.2f", a, tok.Light["accent"], bg, c)
			}
		}
		for _, bg := range append(darkBg, tok.Dark["accent-soft"]) {
			if c := contrastHex(tok.Dark["accent"], bg); c < 4.5 {
				t.Errorf("%s: dark accent %s on %s has contrast %.2f", a, tok.Dark["accent"], bg, c)
			}
		}
		if tok.Light["focus"] != tok.Light["accent"] || tok.Dark["focus"] != tok.Dark["accent"] {
			t.Errorf("%s: focus must equal the theme accent", a)
		}
		if tok.Light["focus-on-ink"] != tok.Dark["accent"] || tok.Dark["focus-on-ink"] != tok.Light["accent"] {
			t.Errorf("%s: focus-on-ink must be the other theme's accent", a)
		}
		if tok.Light["on-accent"] != "#ffffff" || tok.Dark["on-accent"] != "#101113" {
			t.Errorf("%s: on-accent %s / %s", a, tok.Light["on-accent"], tok.Dark["on-accent"])
		}
		for _, set := range []TokenSet{tok.Light, tok.Dark} {
			if len(set) != 5 {
				t.Errorf("%s: token set has %d keys", a, len(set))
			}
		}
	}
}

func TestDeriveExtremes(t *testing.T) {
	grey, _ := Derive("#808080", "")
	for name, set := range map[string]TokenSet{"light": grey.Light, "dark": grey.Dark} {
		for k, v := range set {
			if k == "on-accent" { // a fixed colour, not derived
				continue
			}
			if v[1:3] != v[3:5] || v[3:5] != v[5:7] {
				t.Errorf("grey %s %s = %s is not a grey", name, k, v)
			}
		}
	}
	for _, a := range []string{"#808080", "#000000"} {
		tok, _ := Derive(a, "")
		for _, set := range []TokenSet{tok.Light, tok.Dark} {
			for k, v := range set {
				if strings.Contains(v, "NaN") {
					t.Errorf("%s: %s = %q", a, k, v)
				}
			}
		}
	}
	tok, _ := Derive("#ffd600", "")
	want := hueOf("#ffd600")
	for name, hex := range map[string]string{"light": tok.Light["accent"], "dark": tok.Dark["accent"]} {
		d := math.Abs(hueOf(hex) - want)
		if d > 180 {
			d = 360 - d
		}
		if d > 10 {
			t.Errorf("%s accent %s drifted %.1f degrees from the hue of #ffd600", name, hex, d)
		}
	}
}

func TestDeriveKeepsPassing(t *testing.T) {
	tok, _ := Derive("#0a6f78", "")
	if tok.Light["accent"] != "#0a6f78" || tok.AdjustedLight {
		t.Fatalf("passing accent changed: %s adjusted=%v", tok.Light["accent"], tok.AdjustedLight)
	}
}

func TestDeriveAdjustedFlags(t *testing.T) {
	// Yellow is too light for the light theme but already fits the dark one.
	tok, _ := Derive("#ffd600", "")
	if !tok.AdjustedLight || tok.Light["accent"] == "#ffd600" {
		t.Errorf("yellow must be darkened for the light theme: %+v", tok.Light)
	}
	if tok.AdjustedDark || tok.Dark["accent"] != "#ffd600" {
		t.Errorf("yellow must stay as it is in the dark theme: %+v", tok.Dark)
	}
}

func TestDeriveExplicitDark(t *testing.T) {
	tok, _ := Derive("#0a6f78", "#4cc3cb")
	if tok.Dark["accent"] != "#4cc3cb" || tok.AdjustedDark {
		t.Fatalf("explicit dark accent changed: %s adjusted=%v", tok.Dark["accent"], tok.AdjustedDark)
	}
	if PassesDark("#1d3557") {
		t.Error("#1d3557 must not pass the dark theme")
	}
	if !PassesDark("#4cc3cb") {
		t.Error("#4cc3cb must pass the dark theme")
	}
	if PassesDark("nope") {
		t.Error("a malformed colour must not pass")
	}
}

// Only accentDark set: the light theme keeps today's tokens.
func TestDeriveDarkOnly(t *testing.T) {
	tok, ok := Derive("", "#4cc3cb")
	if !ok {
		t.Fatal("nothing derived")
	}
	want := TokenSet{"accent": "#0a6f78", "accent-soft": "#ddefef", "focus": "#0a6f78", "focus-on-ink": "#4cc3cb", "on-accent": "#ffffff"}
	for k, v := range want {
		if tok.Light[k] != v {
			t.Errorf("light %s = %q, want %q", k, tok.Light[k], v)
		}
	}
	if tok.AdjustedLight || tok.AdjustedDark || tok.Dark["accent"] != "#4cc3cb" {
		t.Errorf("unexpected dark side: %+v", tok)
	}
}

// The admin's TypeScript copy pins the same string.
func TestCSS(t *testing.T) {
	tok, _ := Derive("#0a6f78", "")
	const want = `html[data-theme="light"], html[data-theme="system"] {
  --openholm-color-accent: #0a6f78;
  --openholm-color-accent-soft: #d1f3f6;
  --openholm-color-focus: #0a6f78;
  --openholm-color-focus-on-ink: #4ea2ab;
  --openholm-color-on-accent: #ffffff;
}
html[data-theme="dark"] {
  --openholm-color-accent: #4ea2ab;
  --openholm-color-accent-soft: #02353a;
  --openholm-color-focus: #4ea2ab;
  --openholm-color-focus-on-ink: #0a6f78;
  --openholm-color-on-accent: #101113;
}
@media (prefers-color-scheme: dark) {
  html[data-theme="system"] {
    --openholm-color-accent: #4ea2ab;
    --openholm-color-accent-soft: #02353a;
    --openholm-color-focus: #4ea2ab;
    --openholm-color-focus-on-ink: #0a6f78;
    --openholm-color-on-accent: #101113;
  }
}
`
	if got := CSS(tok); got != want {
		t.Fatalf("CSS output changed.\nwant:\n%s\ngot:\n%s", want, got)
	}
}

// Body text keeps 4.5:1 on the soft tints.
func TestSoftTextContrast(t *testing.T) {
	for _, a := range accents {
		tok, _ := Derive(a, "")
		if c := contrastHex("#17181b", tok.Light["accent-soft"]); c < 4.5 {
			t.Errorf("%s: text on light soft %s has contrast %.2f", a, tok.Light["accent-soft"], c)
		}
		if c := contrastHex("#ececee", tok.Dark["accent-soft"]); c < 4.5 {
			t.Errorf("%s: text on dark soft %s has contrast %.2f", a, tok.Dark["accent-soft"], c)
		}
	}
}

type vector struct {
	Accent        string   `json:"accent"`
	AccentDark    string   `json:"accentDark"`
	Light         TokenSet `json:"light"`
	Dark          TokenSet `json:"dark"`
	AdjustedLight bool     `json:"adjustedLight"`
	AdjustedDark  bool     `json:"adjustedDark"`
}

// The admin's TypeScript copy of Derive is tested against this file.
func TestDeriveVectors(t *testing.T) {
	path := filepath.Join("..", "admin", "src", "brand", "derive.vectors.json")
	var got []vector
	in := [][2]string{}
	for _, a := range accents {
		in = append(in, [2]string{a, ""})
	}
	in = append(in, [2]string{"", "#4cc3cb"}, [2]string{"#0a6f78", "#4cc3cb"})
	for _, p := range in {
		tok, ok := Derive(p[0], p[1])
		if !ok {
			t.Fatalf("%v: nothing derived", p)
		}
		got = append(got, vector{p[0], p[1], tok.Light, tok.Dark, tok.AdjustedLight, tok.AdjustedDark})
	}
	if *update {
		b, err := json.MarshalIndent(got, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read vectors (run with -update to write them): %v", err)
	}
	var want []vector
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if string(a) != string(b) {
		t.Fatalf("vectors file is stale; run with -update.\nwant %s\ngot  %s", b, a)
	}
}

// hueOf is the OKLCH hue in degrees of a #rrggbb colour.
func hueOf(hex string) float64 {
	r, g, b, _ := parseHex(hex)
	_, _, h := srgbToOKLCH(r, g, b)
	return h
}
