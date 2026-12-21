package media

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
)

const dirtySVG = `<?xml version="1.0" encoding="UTF-8"?>
<?xml-stylesheet href="https://evil.example/x.css"?>
<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd" [
  <!ENTITY ns_svg "http://www.w3.org/2000/svg">
]>
<!-- Generator: a drawing app -->
<svg xmlns="&ns_svg;" xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:x="http://www.w3.org/2000/svg"
     xmlns:sodipodi="http://sodipodi.sourceforge.net/DTD/sodipodi-0.dtd"
     viewBox="0 0 120 60" width="100%" onload="alert(1)">
  <script>alert(2)</script>
  <x:script>alert(3)</x:script>
  <sodipodi:namedview id="nv"/>
  <metadata><rdf>who and where</rdf></metadata>
  <style>.a{fill:#f00} .b{fill:url(#g)}</style>
  <style>@import url(https://evil.example/y.css);</style>
  <style>svg{background-image:image-set("https://evil.example/s.png" 1x)}</style>
  <style>@font-face{font-family:f;src:url(#x) format("woff")} .c{fill:url(#g)}</style>
  <style>.d{fill:u\72l(https://evil.example/e.svg#z)}</style>
  <defs>
    <linearGradient id="g"><stop offset="0" stop-color="#fff"/><stop offset="1" stop-color="#000"/></linearGradient>
    <circle id="dot" r="4"/>
  </defs>
  <g class="a" onclick="alert(4)" transform="translate(1 2)">
    <rect x="1" y="2" width="10" height="20" fill="url(#g)" style="stroke:url(#g)"/>
    <rect x="1" y="2" width="10" height="20" fill="url(https://evil.example/f.svg#a)" style="fill:url('//evil.example/b.svg#c');stroke:red"/>
    <path d="M0 0L10 10z"/>
    <path d="M1 1" fill="u\72l(https://evil.example/p.svg#a)" mask="u\72l(https://evil.example/x.png)"/>
    <path d="M2 2" filter="url( 'https://evil.example/f.svg#x' )" clip-path="URL(&quot;//evil.example/c#d&quot;)"/>
    <path d="M3 3" style="background-image:-webkit-image-set(&quot;https://evil.example/w.png&quot; 1x)"/>
    <path d="M5 5" style="fill:image(&quot;https://evil.example/i.png&quot;)"/>
    <path d="M4 4" marker-end="url(#m) url(https://evil.example/m)" stroke="url(&quot;#g&quot;)"/>
    <use href="#dot" x="5"/>
    <use xlink:href="#dot" x="9"/>
    <use href="https://evil.example/sprite.svg#icon"/>
    <use xlink:href="data:image/svg+xml;base64,PHN2Zz4="/>
    <a href="javascript:alert(5)"><text x="0" y="50">link &amp; text</text></a>
    <text x="0" y="40">Hello &amp; <tspan font-weight="bold">world</tspan></text>
    <animate attributeName="href" to="javascript:alert(6)"/>
    <set attributeName="onmouseover" to="alert(7)"/>
    <image href="https://evil.example/track.png" width="1" height="1"/>
    <foreignObject width="10" height="10"><iframe xmlns="http://www.w3.org/1999/xhtml" src="javascript:alert(8)"/></foreignObject>
  </g>
</svg>`

func TestSVGSanitised(t *testing.T) {
	out, w, h, err := sanitizeSVG([]byte(dirtySVG))
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, bad := range []string{"script", "alert", "onload", "onclick", "foreignObject", "iframe", "evil.example",
		"javascript", "data:", "metadata", "who and where", "namedview", "sodipodi", "@import", "<a ", "animate", "<set",
		"<image", "stroke:red", "image-set", `\72`, "url(#m)", "DOCTYPE", "ENTITY", "xml-stylesheet", "Generator"} {
		if strings.Contains(got, bad) {
			t.Errorf("sanitised SVG keeps %q:\n%s", bad, got)
		}
	}
	for _, keep := range []string{`<svg xmlns="http://www.w3.org/2000/svg"`, `viewBox="0 0 120 60"`, `<rect x="1" y="2" width="10" height="20" fill="url(#g)" style="stroke:url(#g)"/>`,
		`<path d="M0 0L10 10z"/>`, `<path d="M1 1"/>`, `<path d="M2 2"/>`, `<path d="M3 3"/>`, `<path d="M5 5"/>`, `<path d="M4 4" stroke="url(&quot;#g&quot;)"/>`,
		`@font-face{font-family:f;src:url(#x) format("woff")} .c{fill:url(#g)}`, `<use href="#dot" x="5"/>`, `<use xlink:href="#dot" x="9"/>`, `<linearGradient id="g">`,
		`<stop offset="0" stop-color="#fff"/>`, `.a{fill:#f00} .b{fill:url(#g)}`, `<g class="a" transform="translate(1 2)">`,
		`Hello &amp; <tspan font-weight="bold">world</tspan>`} {
		if !strings.Contains(got, keep) {
			t.Errorf("sanitised SVG lost %q:\n%s", keep, got)
		}
	}
	if w != 120 || h != 60 {
		t.Errorf("size %dx%d, want 120x60 from the viewBox", w, h)
	}
	// The result is well-formed XML.
	d := xml.NewDecoder(bytes.NewReader(out))
	for {
		if _, err := d.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("output is not XML: %v\n%s", err, got)
		}
	}
}

func TestSVGRefused(t *testing.T) {
	for name, src := range map[string]string{
		"html root":       `<html><svg/></html>`,
		"not xml":         `<svg><g></svg>`,
		"external entity": `<!DOCTYPE svg [<!ENTITY x SYSTEM "file:///etc/passwd">]><svg xmlns="http://www.w3.org/2000/svg"><text>&x;</text></svg>`,
		"other namespace": `<svg xmlns="http://www.w3.org/1999/xhtml"/>`,
		"too deep":        strings.Repeat("<g>", 600) + strings.Repeat("</g>", 600),
	} {
		if name == "too deep" {
			src = `<svg xmlns="http://www.w3.org/2000/svg">` + src + `</svg>`
		}
		if _, _, _, err := sanitizeSVG([]byte(src)); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: err = %v, want ErrUnsupported", name, err)
		}
	}
}

func TestSVGSize(t *testing.T) {
	for src, want := range map[string][2]int{
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0,0,24.4,10.6"/>`:                  {24, 11},
		`<svg xmlns="http://www.w3.org/2000/svg" width="300" height="150px"/>`:               {300, 150},
		`<svg xmlns="http://www.w3.org/2000/svg" width="50%" height="2em"/>`:                 {0, 0},
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 -5 10" width="7" height="8"/>`: {7, 8},
	} {
		_, w, h, err := sanitizeSVG([]byte(src))
		if err != nil || w != want[0] || h != want[1] {
			t.Errorf("%s: %dx%d %v, want %v", src, w, h, err, want)
		}
	}
}

// An SVG upload is stored sanitised.
func TestUploadSVG(t *testing.T) {
	s, _ := tempStore(t)
	it, err := upload(s, "logo.svg", []byte(dirtySVG))
	if err != nil {
		t.Fatal(err)
	}
	out := stored(t, s, it)
	if it.Kind != KindSVG || it.MIME != "image/svg+xml" || it.Width != 120 || bytes.Contains(out, []byte("script")) || it.Size != int64(len(out)) {
		t.Errorf("item %+v, stored %q", it, out)
	}
}
