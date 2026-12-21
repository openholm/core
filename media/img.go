package media

import (
	"html/template"
	"regexp"
	"strconv"
	"strings"

	"openholm.com/core/theme"
)

// ImgSize is one file of a picture: its URL and size in pixels (0 when unknown).
type ImgSize struct {
	URL           string
	Width, Height int
}

// ImgSet is a picture as the img func prints it: Src is the file shown by default (src, width, height); Srcset
// lists every size, smallest first, and is empty for a file shown as is (SVG, GIF).
type ImgSet struct {
	Src    ImgSize
	Srcset []ImgSize
}

// ImgAttrs are the rest of an <img>.
type ImgAttrs struct {
	Alt   string
	Class string
	Sizes string // "" means "(max-width: Wpx) 100vw, Wpx" for the default width W
	Color string // dominant colour "#rrggbb" painted while the file loads; anything else, or a pair, is left out
	Eager bool   // loading="eager" fetchpriority="high" instead of loading="lazy" decoding="async"
}

var colorRe = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// ImgHTML is the markup of main: an <img> with srcset, sizes, width and height; with dark, a
// <picture> whose first source serves dark in a dark colour scheme. Every value is escaped for an attribute.
func ImgHTML(main ImgSet, dark *ImgSet, a ImgAttrs) template.HTML {
	sizes := a.Sizes
	if sizes == "" && main.Src.Width > 0 {
		w := strconv.Itoa(main.Src.Width)
		sizes = "(max-width: " + w + "px) 100vw, " + w + "px"
	}
	var b strings.Builder
	if dark != nil {
		b.WriteString(`<picture><source media="(prefers-color-scheme: dark)"`)
		if len(dark.Srcset) == 0 {
			attr(&b, "srcset", dark.Src.URL)
		} else {
			attr(&b, "srcset", srcset(dark.Srcset))
			darkSizes := a.Sizes
			if darkSizes == "" {
				darkSizes = sizes
			}
			if darkSizes != "" {
				attr(&b, "sizes", darkSizes)
			}
		}
		// Another size than the light file's keeps its own box (no layout shift).
		if dark.Src.Width > 0 && dark.Src.Height > 0 && (dark.Src.Width != main.Src.Width || dark.Src.Height != main.Src.Height) {
			attr(&b, "width", strconv.Itoa(dark.Src.Width))
			attr(&b, "height", strconv.Itoa(dark.Src.Height))
		}
		b.WriteString(">")
	}
	b.WriteString("<img")
	attr(&b, "src", main.Src.URL)
	if len(main.Srcset) > 0 {
		attr(&b, "srcset", srcset(main.Srcset))
		if sizes != "" {
			attr(&b, "sizes", sizes)
		}
	}
	if main.Src.Width > 0 && main.Src.Height > 0 {
		attr(&b, "width", strconv.Itoa(main.Src.Width))
		attr(&b, "height", strconv.Itoa(main.Src.Height))
	}
	attr(&b, "alt", a.Alt)
	if a.Class != "" {
		attr(&b, "class", a.Class)
	}
	if a.Eager {
		b.WriteString(` loading="eager" fetchpriority="high"`)
	} else {
		b.WriteString(` loading="lazy" decoding="async"`)
	}
	// The colour is the light file's: under a dark file it would show through its transparent parts (a window
	// shot's shadow) as a light box, so a pair paints none.
	if dark == nil && colorRe.MatchString(a.Color) {
		attr(&b, "style", "background-color:"+a.Color)
	}
	b.WriteString(">")
	if dark != nil {
		b.WriteString("</picture>")
	}
	return template.HTML(b.String())
}

func attr(b *strings.Builder, name, v string) {
	b.WriteString(" " + name + `="` + template.HTMLEscapeString(v) + `"`)
}

// srcset is "url 200w, url 400w"; a size of unknown width is left out.
func srcset(sizes []ImgSize) string {
	parts := make([]string, 0, len(sizes))
	for _, s := range sizes {
		if s.Width > 0 {
			parts = append(parts, s.URL+" "+strconv.Itoa(s.Width)+"w")
		}
	}
	return strings.Join(parts, ", ")
}

// PresetSet is a picture of a w×h original through preset p, url giving the address of each srcset size. It only
// computes addresses: nothing is built (a missing variant is built when it is first asked for).
func PresetSet(p theme.Preset, w, h int, url func(size int) string) ImgSet {
	var s ImgSet
	primary := PrimarySize(p, w, h)
	for _, size := range p.Widths(w, h) {
		dw, dh := p.Dims(size, w, h)
		is := ImgSize{URL: url(size), Width: dw, Height: dh}
		s.Srcset = append(s.Srcset, is)
		if size == primary {
			s.Src = is
		}
	}
	return s
}

// HasVariants reports whether the file has preset variants: a JPEG, PNG or WebP image of known size.
func (it Item) HasVariants() bool { return it.source(nil).variantable() }

// ItemSet is it through preset name p: its variants, or the original alone for a file without any (SVG, GIF). What pub
// does not name has the core's address, so one srcset may mix both.
func ItemSet(it Item, name string, p theme.Preset, pub Public) ImgSet {
	if !it.HasVariants() {
		return ImgSet{Src: ImgSize{URL: it.URL(pub), Width: it.Width, Height: it.Height}}
	}
	if len(pub.Variants) == 0 {
		return PresetSet(p, it.Width, it.Height, func(size int) string { return it.VariantURL(name, p, size) })
	}
	dir := presetDir(p)
	return PresetSet(p, it.Width, it.Height, func(size int) string {
		if u := pub.Variants[dir+"/"+variantName(it.source(nil), p, size)]; u != "" {
			return u
		}
		return it.VariantURL(name, p, size)
	})
}
