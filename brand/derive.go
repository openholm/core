// Package brand derives the admin's accent tokens from a brand colour and checks brand images. It imports
// nothing from the rest of core, so settings checks, the public endpoints and the tests can all share it.
package brand

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// TokenSet holds one theme's tokens, keyed by the token name without the --openholm-color- prefix. Values are
// lower-case #rrggbb.
type TokenSet map[string]string

// Tokens is the derivation of one brand: a set per theme and whether the colour had to move to pass contrast.
type Tokens struct {
	Light, Dark                 TokenSet
	AdjustedLight, AdjustedDark bool
}

const minContrast = 4.5

// Backgrounds an accent sits on, as in the admin's token sheet.
var (
	lightBackgrounds = []string{"#ffffff", "#f6f6f4", "#efefec"}
	darkBackgrounds  = []string{"#101113", "#17181b", "#1e2024"}
)

// Today's light tokens: the light side when only a dark accent is set, so that saving a dark colour alone
// changes nothing in the light theme.
var defaultLight = TokenSet{
	"accent":      "#0a6f78",
	"accent-soft": "#ddefef",
	"focus":       "#0a6f78",
	"on-accent":   "#ffffff",
}

const (
	lightOnAccent = "#ffffff"
	darkOnAccent  = "#101113"
)

// Derive builds both themes from the brand colours. It reports false when there is nothing to emit.
// A malformed colour counts as not set. A given accentDark is used as it is; PassesDark is its refusal rule.
func Derive(accent, accentDark string) (Tokens, bool) {
	accent, accentDark = normalize(accent), normalize(accentDark)
	if accent == "" && accentDark == "" {
		return Tokens{}, false
	}
	var t Tokens
	var lightAccent, darkAccent string
	if accent != "" {
		lightAccent = fit(accent, false)
		t.AdjustedLight = lightAccent != accent
		t.Light = lightSet(lightAccent, softOf(accent, false))
	} else {
		lightAccent = defaultLight["accent"]
		t.Light = TokenSet{}
		for k, v := range defaultLight {
			t.Light[k] = v
		}
	}
	// The soft tint takes the hue of the colour the dark accent came from, as fit does.
	darkStart := accent
	if accentDark != "" {
		darkStart = accentDark
		darkAccent = accentDark
	} else {
		darkAccent = fit(accent, true)
		t.AdjustedDark = darkAccent != accent
	}
	t.Dark = TokenSet{
		"accent":       darkAccent,
		"accent-soft":  softOf(darkStart, true),
		"focus":        darkAccent,
		"focus-on-ink": lightAccent,
		"on-accent":    darkOnAccent,
	}
	t.Light["focus-on-ink"] = darkAccent
	return t, true
}

func lightSet(accent, soft string) TokenSet {
	return TokenSet{
		"accent":      accent,
		"accent-soft": soft,
		"focus":       accent,
		"on-accent":   lightOnAccent,
	}
}

// PassesDark reports whether hex keeps 4.5:1 on every dark background, its own soft tint included.
func PassesDark(hex string) bool {
	hex = normalize(hex)
	return hex != "" && passes(hex, softOf(hex, true), true)
}

// normalize lower-cases a #rrggbb colour; anything else is "".
func normalize(hex string) string {
	hex = strings.ToLower(strings.TrimSpace(hex))
	if _, _, _, ok := parseHex(hex); !ok {
		return ""
	}
	return hex
}

func passes(hex, soft string, dark bool) bool {
	bgs := lightBackgrounds
	if dark {
		bgs = darkBackgrounds
	}
	for _, bg := range append([]string{soft}, bgs...) {
		if contrastHex(hex, bg) < minContrast {
			return false
		}
	}
	return true
}

// softOf is the pale (light) or deep (dark) tint of the start colour's hue that the accent also sits on.
func softOf(start string, dark bool) string {
	r, g, b, _ := parseHex(start)
	_, c, h := srgbToOKLCH(r, g, b)
	if dark {
		return oklchToHex(0.30, math.Min(c, 0.05), h)
	}
	return oklchToHex(0.94, math.Min(c, 0.035), h)
}

// fit returns start when it passes on its theme; otherwise the nearest lightness that does, with hue and
// chroma kept as far as the sRGB gamut allows.
func fit(start string, dark bool) string {
	soft := softOf(start, dark)
	if passes(start, soft, dark) {
		return start
	}
	r, g, b, _ := parseHex(start)
	l0, c0, h := srgbToOKLCH(r, g, b)
	try := func(l float64) string { return oklchToHex(l, c0, h) }
	// lo always fails the rule and hi always passes (black on light, white on dark); keep that invariant.
	lo, hi := l0, 0.0
	if dark {
		hi = 1.0
	}
	for i := 0; i < 40; i++ {
		mid := (lo + hi) / 2
		if passes(try(mid), soft, dark) {
			hi = mid
		} else {
			lo = mid
		}
	}
	return try(hi)
}

// contrastHex is the WCAG contrast ratio of two #rrggbb colours.
func contrastHex(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func luminance(hex string) float64 {
	r, g, b, _ := parseHex(hex)
	return 0.2126*toLinear(r) + 0.7152*toLinear(g) + 0.0722*toLinear(b)
}

// parseHex reads #rrggbb into 0..1 channels.
func parseHex(hex string) (r, g, b float64, ok bool) {
	if len(hex) != 7 || hex[0] != '#' {
		return 0, 0, 0, false
	}
	v, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return float64(v>>16&0xff) / 255, float64(v>>8&0xff) / 255, float64(v&0xff) / 255, true
}

func toLinear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func fromLinear(c float64) float64 {
	if c <= 0.0031308 {
		return c * 12.92
	}
	return 1.055*math.Pow(c, 1/2.4) - 0.055
}

// srgbToOKLCH converts sRGB channels (0..1) to OKLCH, hue in degrees.
func srgbToOKLCH(r, g, b float64) (l, c, h float64) {
	r, g, b = toLinear(r), toLinear(g), toLinear(b)
	lc := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	mc := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	sc := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	l = 0.2104542553*lc + 0.7936177850*mc - 0.0040720468*sc
	a := 1.9779984951*lc - 2.4285922050*mc + 0.4505937099*sc
	bb := 0.0259040371*lc + 0.7827717662*mc - 0.8086757660*sc
	c = math.Hypot(a, bb)
	if c < 1e-4 {
		// A pure grey has no hue; float noise must not invent one.
		return l, 0, 0
	}
	h = math.Atan2(bb, a) * 180 / math.Pi
	if h < 0 {
		h += 360
	}
	return l, c, h
}

// oklchToLinear is the linear sRGB of an OKLCH colour, not clamped.
func oklchToLinear(l, c, h float64) (r, g, b float64) {
	a := c * math.Cos(h*math.Pi/180)
	bb := c * math.Sin(h*math.Pi/180)
	lc := l + 0.3963377774*a + 0.2158037573*bb
	mc := l - 0.1055613458*a - 0.0638541728*bb
	sc := l - 0.0894841775*a - 1.2914855480*bb
	lc, mc, sc = lc*lc*lc, mc*mc*mc, sc*sc*sc
	return 4.0767416621*lc - 3.3077115913*mc + 0.2309699292*sc,
		-1.2684380046*lc + 2.6097574011*mc - 0.3413193965*sc,
		-0.0041960863*lc - 0.7034186147*mc + 1.7076147010*sc
}

func inGamut(r, g, b float64) bool {
	const eps = 1e-6
	return r >= -eps && r <= 1+eps && g >= -eps && g <= 1+eps && b >= -eps && b <= 1+eps
}

// oklchToHex clips chroma until the colour fits the sRGB gamut (hue and lightness kept), then rounds to #rrggbb.
func oklchToHex(l, c, h float64) string {
	l = math.Max(0, math.Min(1, l))
	r, g, b := oklchToLinear(l, c, h)
	if !inGamut(r, g, b) {
		lo, hi := 0.0, c
		for i := 0; i < 40; i++ {
			mid := (lo + hi) / 2
			if mr, mg, mb := oklchToLinear(l, mid, h); inGamut(mr, mg, mb) {
				lo = mid
			} else {
				hi = mid
			}
		}
		r, g, b = oklchToLinear(l, lo, h)
	}
	return fmt.Sprintf("#%02x%02x%02x", to8(r), to8(g), to8(b))
}

func to8(linear float64) int {
	v := math.Round(fromLinear(math.Max(0, math.Min(1, linear))) * 255)
	return int(math.Max(0, math.Min(255, v)))
}
