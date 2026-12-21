package theme

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParsePreset(t *testing.T) {
	ok := map[string]Preset{
		"fill 1200x630 webp q80": {Op: "fill", W: 1200, H: 630, Format: "webp", Quality: 80},
		"fit x400":               {Op: "fit", H: 400, Format: "webp", Quality: 80},
		"fit 480x webp q75":      {Op: "fit", W: 480, Format: "webp", Quality: 75},
		"fill 32x32 png":         {Op: "fill", W: 32, H: 32, Format: "png"},
		"fill 32x32 png q50":     {Op: "fill", W: 32, H: 32, Format: "png"}, // quality ignored for png
		"resize 800x jpeg":       {Op: "resize", W: 800, Format: "jpeg", Quality: 80},
		"fit 600x q100":          {Op: "fit", W: 600, Format: "webp", Quality: 100},
		"  fit   4000x4000  ":    {Op: "fit", W: 4000, H: 4000, Format: "webp", Quality: 80},
	}
	for s, want := range ok {
		got, err := ParsePreset(s)
		if err != nil || got != want {
			t.Errorf("ParsePreset(%q) = %+v, %v; want %+v", s, got, err, want)
		}
	}
	for _, s := range []string{
		"fill 1200x", "crop 1x1", "fit 600x q0", "fit x", "fit 0x10", "fit 4001x", "fit 600x gif", "fit 600x q101",
		"fit 600x webp q80 extra", "fit", "", "fit 600", "fit -1x", "fit +5x", "fit 600x q", "fit 600x qq", "resize 800x600",
		"fit 600x q80 webp", "fit 1.5x",
	} {
		if p, err := ParsePreset(s); err == nil {
			t.Errorf("ParsePreset(%q) = %+v, want an error", s, p)
		}
	}
	// The canonical form parses back to the same preset.
	for s := range ok {
		p, _ := ParsePreset(s)
		if q, err := ParsePreset(p.String()); err != nil || q != p {
			t.Errorf("round trip of %q via %q = %+v, %v", s, p.String(), q, err)
		}
	}
	if got := BuiltinPresets()["social"].String(); got != "fill 1200x630 jpeg q85" {
		t.Errorf("social = %q", got)
	}
}

func TestSrcsetWidths(t *testing.T) {
	fit600 := Preset{Op: "fit", W: 600, Format: "webp", Quality: 80}
	for _, c := range []struct {
		p      Preset
		ow, oh int
		want   []int
	}{
		{fit600, 2000, 1000, []int{300, 600, 900, 1200}},
		{fit600, 700, 300, []int{300, 600}},
		{fit600, 600, 300, []int{300, 600}},
		{fit600, 200, 100, []int{200}},
		// Height-only presets count heights.
		{Preset{Op: "fit", H: 400, Format: "webp"}, 3000, 1000, []int{200, 400, 600, 800}},
		{Preset{Op: "resize", H: 400, Format: "webp"}, 3000, 500, []int{200, 400}},
		// fill is limited by the largest crop of its aspect: 2000x500 holds at most 952x500 of 1200:630.
		{Preset{Op: "fill", W: 1200, H: 630, Format: "webp"}, 2000, 500, []int{600}},
		{Preset{Op: "fill", W: 1200, H: 630, Format: "webp"}, 500, 2000, []int{500}},
		// Odd widths round, duplicates go.
		{Preset{Op: "fit", W: 3, Format: "webp"}, 100, 100, []int{2, 3, 5, 6}},
		{Preset{Op: "fit", W: 1, Format: "webp"}, 100, 100, []int{1, 2}},
		{fit600, 0, 0, nil},
		// No variant goes over VariantMaxPixels: 1732x1732 at most from a square original, 2121x1414 from 3:2.
		{Preset{Op: "fit", W: 4000, Format: "webp"}, 5000, 5000, []int{1732}},
		{Preset{Op: "fit", W: 1200, Format: "webp"}, 5000, 5000, []int{600, 1200}},
		{Preset{Op: "fit", W: 1200, Format: "webp"}, 6000, 4000, []int{600, 1200, 1800}},
		{Preset{Op: "fit", W: 1200, Format: "webp"}, 6000, 6000, []int{600, 1200}},
		{Preset{Op: "fill", W: 1200, H: 630, Format: "webp"}, 6000, 4000, []int{600, 1200, 1800}},
		{Preset{Op: "fill", W: 2000, H: 2000, Format: "webp"}, 5000, 5000, []int{1000}},
		{Preset{Op: "fit", H: 3000, Format: "webp"}, 5000, 5000, []int{1500}},
	} {
		if got := c.p.Widths(c.ow, c.oh); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s on %dx%d: widths %v, want %v", c.p, c.ow, c.oh, got, c.want)
		}
	}
}

func TestNoUpscale(t *testing.T) {
	p, err := ParsePreset("resize 1200x")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Widths(400, 300); !reflect.DeepEqual(got, []int{400}) {
		t.Fatalf("widths = %v, want [400]", got)
	}
	if w, h := p.Dims(400, 400, 300); w != 400 || h != 300 {
		t.Errorf("dims = %dx%d, want the original 400x300", w, h)
	}
	for _, c := range []struct {
		spec         string
		size, ow, oh int
		wantW, wantH int
	}{
		{"fit 600x400", 600, 2000, 1000, 600, 300},
		{"fit 600x400", 600, 1000, 4000, 100, 400},
		{"fit 600x400", 1200, 1000, 400, 1000, 400}, // the box holds the whole original: never larger
		{"fill 1200x630", 600, 4000, 3000, 600, 315},
		{"fill 1200x630", 5000, 2000, 500, 952, 500},
		{"resize x400", 200, 3000, 1000, 600, 200},
		{"fit x400", 800, 3000, 1000, 2400, 800},
	} {
		p, err := ParsePreset(c.spec)
		if err != nil {
			t.Fatal(err)
		}
		if w, h := p.Dims(c.size, c.ow, c.oh); w != c.wantW || h != c.wantH {
			t.Errorf("%s size %d of %dx%d = %dx%d, want %dx%d", c.spec, c.size, c.ow, c.oh, w, h, c.wantW, c.wantH)
		}
	}
}

func TestLoadParsesPresets(t *testing.T) {
	th := loadWith(t, nil, map[string]string{"theme.json": `{"id":"basic","name":"Basic","version":"0.1.0",
		"presets":{"cover":"fill 1200x630 webp q80","thumb":"fit 600x webp q75"}}`})
	if got := th.Presets["cover"]; got != (Preset{Op: "fill", W: 1200, H: 630, Format: "webp", Quality: 80}) {
		t.Errorf("cover = %+v", got)
	}
	if len(th.Presets) != 2 {
		t.Errorf("presets = %v", th.Presets)
	}
	for body, want := range map[string]string{
		`{"card":"fill 800x"}`:         `preset "card"`,
		`{"Card":"fit 800x"}`:          `preset "Card"`,
		`{"social":"fit 800x"}`:        `preset "social" is built in`,
		`{"a/b":"fit 800x"}`:           `preset "a/b"`,
		`{"ok":"fit 1x","bad":"blur"}`: `preset "bad"`,
	} {
		dir := filepath.Join(t.TempDir(), "basic")
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "theme.json"), []byte(`{"id":"basic","presets":`+body+`}`), 0o644)
		if _, err := Load(dir, nil, nil, nil, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", body, err, want)
		}
	}
}
