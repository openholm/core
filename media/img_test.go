package media

import (
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"openholm.com/core/theme"
)

func TestFieldSchema(t *testing.T) {
	got := Field(FieldOpts{Types: []string{"image", "svg"}, Pair: true, Title: "Cover", Label: "Shown on top"})
	want := `{"type":"object","title":"Cover","description":"Shown on top","x-openholm-widget":"media",` +
		`"x-openholm-media":{"types":["image","svg"],"pair":true},"additionalProperties":false,"required":["id"],` +
		`"properties":{"id":{"type":"string","pattern":"^[0-9a-f]{12}$"},"alt":{"type":"string","maxLength":300},` +
		`"dark":{"type":"object","additionalProperties":false,"required":["id"],` +
		`"properties":{"id":{"type":"string","pattern":"^[0-9a-f]{12}$"}}}}}`
	if got != want {
		t.Errorf("Field =\n%s\nwant\n%s", got, want)
	}
	// No pair: no dark slot; no types: images.
	plain := Field(FieldOpts{})
	if strings.Contains(plain, `"dark"`) || strings.Contains(plain, `"title"`) ||
		!strings.Contains(plain, `"x-openholm-media":{"types":["image"],"pair":false}`) {
		t.Errorf("plain Field = %s", plain)
	}

	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("mem:///f.json", doc); err != nil {
		t.Fatal(err)
	}
	s, err := c.Compile("mem:///f.json")
	if err != nil {
		t.Fatal(err)
	}
	for v, ok := range map[string]bool{
		`{"id":"0123456789ab","alt":"A cat"}`:                true,
		`{"id":"0123456789ab","dark":{"id":"ba9876543210"}}`: true,
		`{"alt":"no id"}`:                  false,
		`{"id":"0123456789AB"}`:            false,
		`{"id":"0123456789ab","lcp":true}`: false, // lcp is set in views only
		`{"id":"0123456789ab","dark":{"id":"ba9876543210","alt":"x"}}`:   false,
		`{"id":"0123456789ab","alt":"` + strings.Repeat("a", 301) + `"}`: false,
	} {
		inst, err := jsonschema.UnmarshalJSON(strings.NewReader(v))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Validate(inst); (err == nil) != ok {
			t.Errorf("validate %s: err %v, want ok %v", v, err, ok)
		}
	}
}

func set(src string, w, h int, sizes ...ImgSize) ImgSet {
	return ImgSet{Src: ImgSize{URL: src, Width: w, Height: h}, Srcset: sizes}
}

func TestImgHTML(t *testing.T) {
	main := set("/m/400.webp", 400, 280, ImgSize{"/m/200.webp", 200, 140}, ImgSize{"/m/400.webp", 400, 280}, ImgSize{"/m/800.webp", 800, 560})
	lazy := `<img src="/m/400.webp" srcset="/m/200.webp 200w, /m/400.webp 400w, /m/800.webp 800w" ` +
		`sizes="(max-width: 400px) 100vw, 400px" width="400" height="280" alt="A cat" loading="lazy" decoding="async" ` +
		`style="background-color:#a1b2c3">`
	if got := string(ImgHTML(main, nil, ImgAttrs{Alt: "A cat", Color: "#a1b2c3"})); got != lazy {
		t.Errorf("lazy =\n%s\nwant\n%s", got, lazy)
	}
	eager := `<img src="/m/400.webp" srcset="/m/200.webp 200w, /m/400.webp 400w, /m/800.webp 800w" ` +
		`sizes="100vw" width="400" height="280" alt="" class="hero" loading="eager" fetchpriority="high">`
	if got := string(ImgHTML(main, nil, ImgAttrs{Class: "hero", Sizes: "100vw", Color: "red;x", Eager: true})); got != eager {
		t.Errorf("eager =\n%s\nwant\n%s", got, eager)
	}
	// An original alone (SVG, GIF): no srcset, no sizes; unknown size: no width/height.
	if got := string(ImgHTML(set("/_media/p/logo.svg", 120, 60), nil, ImgAttrs{Alt: "Logo"})); got !=
		`<img src="/_media/p/logo.svg" width="120" height="60" alt="Logo" loading="lazy" decoding="async">` {
		t.Errorf("original = %s", got)
	}
	if got := string(ImgHTML(set("/x.svg", 0, 0), nil, ImgAttrs{})); got != `<img src="/x.svg" alt="" loading="lazy" decoding="async">` {
		t.Errorf("no size = %s", got)
	}
}

// A pair paints no placeholder colour: the light file's would show under the dark one's transparent parts.
func TestImgHTMLDarkPair(t *testing.T) {
	light := set("/l/400.webp", 400, 280, ImgSize{"/l/200.webp", 200, 140}, ImgSize{"/l/400.webp", 400, 280})
	dark := set("/d/400.webp", 400, 280, ImgSize{"/d/200.webp", 200, 140}, ImgSize{"/d/400.webp", 400, 280})
	want := `<picture><source media="(prefers-color-scheme: dark)" srcset="/d/200.webp 200w, /d/400.webp 400w" ` +
		`sizes="(max-width: 400px) 100vw, 400px">` +
		`<img src="/l/400.webp" srcset="/l/200.webp 200w, /l/400.webp 400w" sizes="(max-width: 400px) 100vw, 400px" ` +
		`width="400" height="280" alt="Chart" loading="lazy" decoding="async"></picture>`
	if got := string(ImgHTML(light, &dark, ImgAttrs{Alt: "Chart", Color: "#a1b2c3"})); got != want {
		t.Errorf("pair =\n%s\nwant\n%s", got, want)
	}
	// A dark file of another size says so; an original alone is a plain srcset.
	svg := set("/d/logo.svg", 120, 60)
	got := string(ImgHTML(light, &svg, ImgAttrs{}))
	if !strings.HasPrefix(got, `<picture><source media="(prefers-color-scheme: dark)" srcset="/d/logo.svg" width="120" height="60"><img src="/l/400.webp"`) {
		t.Errorf("svg dark = %s", got)
	}
}

func TestImgHTMLEscapes(t *testing.T) {
	got := string(ImgHTML(set(`/a"b<c>.png`, 1, 1), nil, ImgAttrs{Alt: `"Tom" & <Jerry>`, Class: `x" onload="y`, Sizes: `<z>`}))
	for _, want := range []string{`src="/a&#34;b&lt;c&gt;.png"`, `alt="&#34;Tom&#34; &amp; &lt;Jerry&gt;"`, `class="x&#34; onload=&#34;y"`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s lacks %s", got, want)
		}
	}
	if strings.Contains(got, `<z>`) || strings.Contains(got, `"Tom"`) {
		t.Errorf("unescaped: %s", got)
	}
}

func TestItemSet(t *testing.T) {
	card, _ := theme.ParsePreset("fit 400x webp q75")
	it := Item{PID: "0123456789ab", Kind: KindImage, MIME: "image/png", Name: "a.png", SHA256: "ab", Width: 1000, Height: 700, FocalX: 0.5, FocalY: 0.5}
	s := ItemSet(it, "card", card, Public{})
	if s.Src.URL != it.VariantURL("card", card, 400) || s.Src.Width != 400 || s.Src.Height != 280 || len(s.Srcset) != 4 {
		t.Fatalf("set = %+v", s)
	}
	for i, size := range []int{200, 400, 600, 800} {
		if s.Srcset[i].URL != it.VariantURL("card", card, size) || s.Srcset[i].Width != size {
			t.Errorf("srcset[%d] = %+v", i, s.Srcset[i])
		}
	}
	// No variants: the original alone, at its own size.
	for _, o := range []Item{
		{PID: "0123456789ab", Kind: KindSVG, MIME: "image/svg+xml", Name: "l.svg", Width: 120, Height: 60},
		{PID: "0123456789ab", Kind: KindGIF, MIME: "image/gif", Name: "a.gif", Width: 30, Height: 20},
	} {
		s := ItemSet(o, "card", card, Public{})
		if s.Src.URL != o.Path() || s.Src.Width != o.Width || s.Src.Height != o.Height || len(s.Srcset) != 0 {
			t.Errorf("%s set = %+v", o.Kind, s)
		}
	}
	// A height-only preset picks its default by height.
	tall, _ := theme.ParsePreset("fit x300 webp")
	if got := PrimarySize(tall, 1000, 1000); got != 300 {
		t.Errorf("PrimarySize height-only = %d, want 300", got)
	}
}
