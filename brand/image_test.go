package brand

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"
)

const webp1x1 = "UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA=="

func pngData(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func dataURL(mime string, raw []byte) string {
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

func TestCheckImage(t *testing.T) {
	p := pngData(t)
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><rect width="1" height="1"/></svg>`
	svgProlog := "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!-- made by hand -->\n<!DOCTYPE svg>\n" + svg
	wrap := func(s string) any { return map[string]any{"data": s} }
	logo := LogoTypes
	cases := []struct {
		name string
		v    any
		max  int
		mime []string
		want string // "" = valid, else a substring of the message
	}{
		{"png", wrap("data:image/png;base64," + p), MaxLogo, logo, ""},
		{"webp", wrap("data:image/webp;base64," + webp1x1), MaxLogo, logo, ""},
		{"svg", wrap(dataURL("image/svg+xml", []byte(svg))), MaxLogo, logo, ""},
		{"svg with prolog and comments", wrap(dataURL("image/svg+xml", []byte(svgProlog))), MaxLogo, logo, ""},
		{"base64 with newlines", wrap("data:image/png;base64," + p[:10] + "\n" + p[10:20] + "\r\n  " + p[20:]), MaxLogo, logo, ""},
		{"svg with charset parameter", wrap("data:image/svg+xml;charset=utf-8;base64," + base64.StdEncoding.EncodeToString([]byte(svg))), MaxLogo, logo, ""},
		{"upper-case prefix", wrap("DATA:image/png;base64," + p), MaxLogo, logo, ""},
		{"payload far over the limit", wrap("data:image/png;base64," + strings.Repeat("A", 4000)), 100, logo, "limit"},
		{"not a data URL", wrap("https://example.com/a.png"), MaxLogo, logo, "data URL"},
		{"not an object", "data:image/png;base64," + p, MaxLogo, logo, "image"},
		{"no data key", map[string]any{}, MaxLogo, logo, "image"},
		{"unknown mime", wrap("data:image/gif;base64," + p), MaxLogo, logo, "PNG"},
		{"png mime, svg bytes", wrap(dataURL("image/png", []byte(svg))), MaxLogo, logo, "PNG"},
		{"webp header, garbage", wrap(dataURL("image/webp", []byte("RIFF\x04\x00\x00\x00WEBPgarbage"))), MaxLogo, logo, "WebP"},
		{"svg root html", wrap(dataURL("image/svg+xml", []byte("<html><body/></html>"))), MaxLogo, logo, "SVG"},
		{"svg not xml", wrap(dataURL("image/svg+xml", []byte("<svg><rect></svg>"))), MaxLogo, logo, "SVG"},
		{"bad base64", wrap("data:image/png;base64,@@@@"), MaxLogo, logo, "base64"},
		{"too large", wrap("data:image/png;base64," + p), 5, logo, "limit"},
		{"favicon webp", wrap("data:image/webp;base64," + webp1x1), MaxFavicon, FaviconTypes, "PNG"},
	}
	for _, c := range cases {
		got := CheckImage(c.v, c.max, c.mime)
		if c.want == "" {
			if got != "" {
				t.Errorf("%s: unexpected message %q", c.name, got)
			}
			continue
		}
		if got == "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: message %q does not mention %q", c.name, got, c.want)
		}
	}
}

func TestCheckImageSizeBoundary(t *testing.T) {
	raw, _ := base64.StdEncoding.DecodeString(pngData(t))
	v := map[string]any{"data": dataURL("image/png", raw)}
	if m := CheckImage(v, len(raw), LogoTypes); m != "" {
		t.Errorf("exactly max bytes refused: %q", m)
	}
	if m := CheckImage(v, len(raw)-1, LogoTypes); m == "" {
		t.Error("max+1 bytes accepted")
	}
}
