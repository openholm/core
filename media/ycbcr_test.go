package media

import (
	"bytes"
	"image"
	"image/color"
	"strconv"
	"testing"

	"github.com/gen2brain/webp"
)

// The build must use gen2brain/webp's built-in codec: every Go build and test runs with -tags=nodynamic.
func TestBuiltWithNoDynamic(t *testing.T) {
	if err := webp.Dynamic(); err == nil || err.Error() != "webp: dynamic disabled" {
		t.Fatalf("webp.Dynamic() = %v; build with GOFLAGS=-tags=nodynamic", err)
	}
}

func webpOf(t *testing.T, c color.NRGBA, lossless bool) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for i := 0; i < len(m.Pix); i += 4 {
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	var b bytes.Buffer
	if err := webp.Encode(&b, m, webp.Options{Quality: 100, Lossless: lossless}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// near reports whether a and b differ by at most 2.
func near(a, b uint8) bool { d := int(a) - int(b); return d >= -2 && d <= 2 }

// A near-black WebP decodes to its own colour, not to the lifted one a full-range reading gives
// ((16,17,19) → (29,32,29), spike 2026-11-17).
func TestWebPLimitedRange(t *testing.T) {
	want := color.NRGBA{16, 17, 19, 255}
	for _, lossless := range []bool{false, true} {
		m, err := decodeWebP(bytes.NewReader(webpOf(t, want, lossless)))
		if err != nil {
			t.Fatal(err)
		}
		got := color.NRGBAModel.Convert(m.At(10, 10)).(color.NRGBA)
		if !near(got.R, want.R) || !near(got.G, want.G) || !near(got.B, want.B) || got.A != 255 {
			t.Errorf("lossless=%v: decoded %v, want %v ±2", lossless, got, want)
		}
	}

	// The fixture does tell: read as full range, the same file lifts the colour.
	raw, err := webp.Decode(bytes.NewReader(webpOf(t, want, false)))
	if err != nil {
		t.Fatal(err)
	}
	if lifted := color.NRGBAModel.Convert(raw.At(10, 10)).(color.NRGBA); lifted.G < 25 {
		t.Errorf("full-range reading %v; the fixture no longer shows the shift", lifted)
	}

	// The upload measures the same colour.
	s, _ := tempStore(t)
	it, err := upload(s, "dark.webp", webpOf(t, want, false))
	if err != nil {
		t.Fatal(err)
	}
	if it.Kind != KindImage || it.MIME != "image/webp" || it.Width != 32 || it.Height != 32 {
		t.Fatalf("item %+v", it)
	}
	r, _ := strconv.ParseUint(it.Color[1:3], 16, 8)
	g, _ := strconv.ParseUint(it.Color[3:5], 16, 8)
	b, _ := strconv.ParseUint(it.Color[5:7], 16, 8)
	if !near(uint8(r), 16) || !near(uint8(g), 17) || !near(uint8(b), 19) {
		t.Errorf("colour %s, want about #101113", it.Color)
	}
}

func TestLimitedRangeFormula(t *testing.T) {
	for _, c := range []struct {
		y, cb, cr uint8
		want      [3]uint8
	}{
		{16, 128, 128, [3]uint8{0, 0, 0}},
		{235, 128, 128, [3]uint8{255, 255, 255}},
		{0, 128, 128, [3]uint8{0, 0, 0}},         // clamped
		{255, 128, 128, [3]uint8{255, 255, 255}}, // clamped
		{82, 90, 240, [3]uint8{255, 0, 0}},       // BT.601 studio red
		{126, 128, 128, [3]uint8{128, 128, 128}},
	} {
		r, g, b := limitedToRGB(c.y, c.cb, c.cr)
		got := [3]uint8{r, g, b}
		for i := range got {
			if !near(got[i], c.want[i]) {
				t.Errorf("Y %d Cb %d Cr %d → %v, want %v", c.y, c.cb, c.cr, got, c.want)
				break
			}
		}
	}
}

// A semi-transparent WebP keeps its alpha.
func TestWebPAlpha(t *testing.T) {
	m, err := decodeWebP(bytes.NewReader(webpOf(t, color.NRGBA{200, 100, 50, 128}, false)))
	if err != nil {
		t.Fatal(err)
	}
	got := color.NRGBAModel.Convert(m.At(4, 4)).(color.NRGBA)
	if got.A < 120 || got.A > 136 || got.R < 190 || got.R > 210 {
		t.Errorf("decoded %v", got)
	}
}

func TestDominantColor(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			c := color.NRGBA{255, 0, 0, 255}
			if x >= 50 {
				c = color.NRGBA{0, 0, 255, 255}
			}
			m.SetNRGBA(x, y, c)
		}
	}
	if got := dominantColor(m); got != "#800080" && got != "#7f0080" && got != "#80007f" && got != "#7f007f" {
		t.Errorf("half red, half blue = %s, want about #800080", got)
	}
	if got := dominantColor(image.NewNRGBA(image.Rect(0, 0, 10, 10))); got != "" {
		t.Errorf("fully transparent = %q, want none", got)
	}
}
