package theme

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Preset is a named image recipe: "fill 1200x630 webp q80".
//
//	preset  = op SP size [SP format] [SP quality]
//	op      = "fit" | "fill" | "resize"
//	size    = [W] "x" [H]          ; at least one of W, H; fill needs both, resize one; 1…4000
//	format  = "webp" | "png" | "jpeg"   ; default webp
//	quality = "q" 1…100                 ; default 80; ignored for png
type Preset struct {
	Op      string // fit, fill or resize
	W, H    int    // 0: free
	Format  string // webp, png or jpeg
	Quality int    // 1…100; 0 for png
}

// Preset limits.
const (
	maxPresetSide  = 4000
	defaultQuality = 80
)

// VariantMaxPixels caps the pixels of one variant (memory budget). Measured on the VPS (2026-11-20): a 4 MP
// encode with alpha peaked at 410 MiB VmHWM under GOMEMLIMIT=400MiB, so 3 MP (about 45 MiB a MP) is the cap.
// A size of a preset's srcset never goes over it.
const VariantMaxPixels = 3_000_000

// PresetName is the shape of a preset name: it is a segment of the variant URL.
var PresetName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// builtinPresets are the core's presets. Their names are reserved.
var builtinPresets = map[string]string{
	"social":      "fill 1200x630 jpeg q85", // JPEG: LinkedIn and some messengers show no preview for a WebP og:image
	"admin-thumb": "fit 480x webp q75",
	"icon-32":     "fill 32x32 png",
	"icon-180":    "fill 180x180 png",
	"icon-192":    "fill 192x192 png",
	"icon-512":    "fill 512x512 png",
}

// BuiltinPresets returns the core's presets, parsed.
func BuiltinPresets() map[string]Preset {
	out := make(map[string]Preset, len(builtinPresets))
	for name, spec := range builtinPresets {
		p, err := ParsePreset(spec)
		if err != nil {
			panic(fmt.Sprintf("built-in preset %q: %v", name, err))
		}
		out[name] = p
	}
	return out
}

// IsBuiltinPreset reports whether name is one of the core's presets.
func IsBuiltinPreset(name string) bool {
	_, ok := builtinPresets[name]
	return ok
}

// ParsePreset parses a preset string; the error says what is wrong with it.
func ParsePreset(s string) (Preset, error) {
	parts := strings.Fields(s)
	if len(parts) < 2 || len(parts) > 4 {
		return Preset{}, errors.New(`want "<fit|fill|resize> <W>x<H> [webp|png|jpeg] [q<1-100>]"`)
	}
	p := Preset{Op: parts[0], Format: "webp", Quality: defaultQuality}
	switch p.Op {
	case "fit", "fill", "resize":
	default:
		return Preset{}, fmt.Errorf("operation %q: use fit, fill or resize", p.Op)
	}
	ws, hs, ok := strings.Cut(parts[1], "x")
	if !ok || (ws == "" && hs == "") {
		return Preset{}, fmt.Errorf("size %q: use <W>x<H>, <W>x or x<H>", parts[1])
	}
	for _, d := range []struct {
		s   string
		dst *int
	}{{ws, &p.W}, {hs, &p.H}} {
		if d.s == "" {
			continue
		}
		n, err := strconv.Atoi(d.s)
		if err != nil || n < 1 || n > maxPresetSide || d.s[0] == '+' || d.s[0] == '0' {
			return Preset{}, fmt.Errorf("size %q: sides are whole numbers 1…%d", parts[1], maxPresetSide)
		}
		*d.dst = n
	}
	if p.Op == "fill" && (p.W == 0 || p.H == 0) {
		return Preset{}, fmt.Errorf("size %q: fill needs both a width and a height", parts[1])
	}
	if p.Op == "resize" && p.W > 0 && p.H > 0 {
		return Preset{}, fmt.Errorf("size %q: resize sets a width (<W>x) or a height (x<H>), not both", parts[1])
	}
	rest := parts[2:]
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "q") {
		switch rest[0] {
		case "webp", "png", "jpeg":
			p.Format = rest[0]
		default:
			return Preset{}, fmt.Errorf("format %q: use webp, png or jpeg", rest[0])
		}
		rest = rest[1:]
	}
	if len(rest) > 0 {
		q, err := strconv.Atoi(strings.TrimPrefix(rest[0], "q"))
		if !strings.HasPrefix(rest[0], "q") || err != nil || q < 1 || q > 100 || rest[0][1] == '+' || rest[0][1] == '0' {
			return Preset{}, fmt.Errorf("quality %q: use q1…q100", rest[0])
		}
		p.Quality = q
		rest = rest[1:]
	}
	if len(rest) > 0 {
		return Preset{}, fmt.Errorf("unexpected %q after the quality", rest[0])
	}
	if p.Format == "png" {
		p.Quality = 0
	}
	return p, nil
}

// String is the preset in its canonical form, the input of variant hashes.
func (p Preset) String() string {
	var b strings.Builder
	b.WriteString(p.Op + " ")
	if p.W > 0 {
		b.WriteString(strconv.Itoa(p.W))
	}
	b.WriteString("x")
	if p.H > 0 {
		b.WriteString(strconv.Itoa(p.H))
	}
	b.WriteString(" " + p.Format)
	if p.Format != "png" {
		b.WriteString(" q" + strconv.Itoa(p.Quality))
	}
	return b.String()
}

// Ext is the file extension of the preset's output, without the dot.
func (p Preset) Ext() string { return p.Format }

// MIME is the media type of the preset's output.
func (p Preset) MIME() string { return "image/" + p.Format }

// byHeight reports whether the preset's sizes count heights: a preset with a height only.
func (p Preset) byHeight() bool { return p.W == 0 }

// maxSize is the largest size (along the preset's axis) an original of ow×oh gives without upscaling and within
// VariantMaxPixels.
func (p Preset) maxSize(ow, oh int) int {
	cap := float64(VariantMaxPixels)
	switch {
	case p.Op == "fill":
		// The crop has the preset's aspect inside the original; the output is size × size·H/W.
		return min(ow, int(math.Floor(float64(oh)*float64(p.W)/float64(p.H))), int(math.Floor(math.Sqrt(cap*float64(p.W)/float64(p.H)))))
	case p.byHeight():
		// The output keeps the original's aspect: (size·ow/oh) × size.
		return min(oh, int(math.Floor(math.Sqrt(cap*float64(oh)/float64(ow)))))
	}
	// fit or resize by width: at most size × size·oh/ow (fit with a box may give less).
	return min(ow, int(math.Floor(math.Sqrt(cap*float64(ow)/float64(oh)))))
}

// Widths lists the sizes of the srcset for an original of ow×oh: {W/2, W, 1.5W, 2W} (W the preset's width, or its
// height for a height-only preset) up to what the original gives without upscaling or going over VariantMaxPixels,
// sorted; just that largest size when none fits. Empty when the original's size is unknown.
func (p Preset) Widths(ow, oh int) []int {
	if ow <= 0 || oh <= 0 {
		return nil
	}
	o := p.maxSize(ow, oh)
	if o < 1 {
		o = 1
	}
	base := p.W
	if p.byHeight() {
		base = p.H
	}
	var out []int
	for _, f := range []float64{0.5, 1, 1.5, 2} {
		if n := int(math.Round(float64(base) * f)); n >= 1 && n <= o {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) == 0 {
		out = []int{o}
	}
	return out
}

// HasSize reports whether size is one of Widths(ow, oh).
func (p Preset) HasSize(size, ow, oh int) bool { return slices.Contains(p.Widths(ow, oh), size) }

// Dims is the output size in pixels of the variant at size (one of Widths) for an original of ow×oh. fit keeps the
// aspect inside size×(size·H/W), fill has the preset's aspect, resize sets the width (or the height); nothing is
// ever larger than the original.
func (p Preset) Dims(size, ow, oh int) (w, h int) {
	if ow <= 0 || oh <= 0 || size <= 0 {
		return 0, 0
	}
	size = min(size, p.maxSize(ow, oh))
	if p.Op == "fill" {
		return size, max(1, int(math.Round(float64(size)*float64(p.H)/float64(p.W))))
	}
	// Scale of the original: the box's width (or height) and, for fit with both sides, its other side.
	scale := float64(size) / float64(ow)
	if p.byHeight() {
		scale = float64(size) / float64(oh)
	} else if p.Op == "fit" && p.H > 0 {
		boxH := float64(size) * float64(p.H) / float64(p.W)
		scale = min(scale, boxH/float64(oh))
	}
	scale = min(scale, 1)
	return max(1, int(math.Round(float64(ow)*scale))), max(1, int(math.Round(float64(oh)*scale)))
}

// parsePresets parses a manifest's presets; a bad one is an error naming it. Built-in names are reserved.
func parsePresets(raw map[string]string) (map[string]Preset, error) {
	out := make(map[string]Preset, len(raw))
	for _, name := range slices.Sorted(maps.Keys(raw)) {
		if !PresetName.MatchString(name) {
			return nil, fmt.Errorf("preset %q: names use lower-case letters, digits, - and _", name)
		}
		if IsBuiltinPreset(name) {
			return nil, fmt.Errorf("preset %q is built in; choose another name", name)
		}
		p, err := ParsePreset(raw[name])
		if err != nil {
			return nil, fmt.Errorf("preset %q: %w", name, err)
		}
		out[name] = p
	}
	return out, nil
}
