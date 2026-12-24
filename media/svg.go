package media

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// SVG sanitising: the file is re-written from its XML token stream through an allow-list of
// SVG 1.1 elements and attributes. Scripts, event handlers, foreignObject, animation, links, images,
// metadata, comments, processing instructions and the DOCTYPE are dropped, and so is every reference
// that leaves the file: an href or xlink:href not starting with "#", a url() to anything but "#…" in an
// attribute, a style attribute or a <style> element, and CSS @import. The sanitised file is also served
// with "Content-Security-Policy: sandbox".

const (
	svgNS   = "http://www.w3.org/2000/svg"
	xlinkNS = "http://www.w3.org/1999/xlink"
	xmlNS   = "http://www.w3.org/XML/1998/namespace"
	// maxSVGDepth caps element nesting.
	maxSVGDepth = 512
	// maxSVGSize caps a dimension read from the file; more is taken as unknown.
	maxSVGSize = 1 << 20
)

var svgElements = setOf(
	"svg", "g", "defs", "symbol", "use", "title", "desc", "style",
	"path", "rect", "circle", "ellipse", "line", "polyline", "polygon",
	"text", "tspan", "textPath",
	"linearGradient", "radialGradient", "stop", "pattern", "clipPath", "mask", "marker",
	"filter", "feBlend", "feColorMatrix", "feComponentTransfer", "feComposite", "feConvolveMatrix",
	"feDiffuseLighting", "feDisplacementMap", "feDistantLight", "feDropShadow", "feFlood", "feFuncA", "feFuncB",
	"feFuncG", "feFuncR", "feGaussianBlur", "feMerge", "feMergeNode", "feMorphology", "feOffset", "fePointLight",
	"feSpecularLighting", "feSpotLight", "feTile", "feTurbulence",
)

var svgAttrs = setOf(
	// core, geometry and structure
	"id", "class", "style", "lang", "tabindex", "version", "baseProfile", "viewBox", "preserveAspectRatio",
	"x", "y", "x1", "y1", "x2", "y2", "cx", "cy", "r", "rx", "ry", "fx", "fy", "fr", "width", "height",
	"d", "points", "pathLength", "transform", "href",
	// presentation
	"fill", "fill-opacity", "fill-rule", "stroke", "stroke-width", "stroke-linecap", "stroke-linejoin",
	"stroke-miterlimit", "stroke-dasharray", "stroke-dashoffset", "stroke-opacity", "opacity", "color",
	"display", "visibility", "overflow", "clip", "clip-path", "clip-rule", "mask", "filter", "marker-start",
	"marker-mid", "marker-end", "paint-order", "vector-effect", "shape-rendering", "text-rendering",
	"image-rendering", "color-interpolation", "color-interpolation-filters", "color-rendering",
	"mix-blend-mode", "isolation", "stop-color", "stop-opacity", "flood-color", "flood-opacity",
	"lighting-color", "transform-origin", "transform-box",
	// text
	"font-family", "font-size", "font-size-adjust", "font-stretch", "font-style", "font-variant", "font-weight",
	"text-anchor", "dominant-baseline", "alignment-baseline", "baseline-shift", "letter-spacing",
	"word-spacing", "text-decoration", "writing-mode", "direction", "unicode-bidi", "dx", "dy", "rotate",
	"textLength", "lengthAdjust", "startOffset", "method", "spacing", "side",
	// gradients, patterns, clipping, masks, markers
	"gradientUnits", "gradientTransform", "spreadMethod", "offset", "patternUnits", "patternContentUnits",
	"patternTransform", "clipPathUnits", "maskUnits", "maskContentUnits", "markerUnits", "markerWidth",
	"markerHeight", "refX", "refY", "orient",
	// filters
	"filterUnits", "primitiveUnits", "in", "in2", "result", "mode", "operator", "k1", "k2", "k3", "k4",
	"values", "type", "tableValues", "slope", "intercept", "amplitude", "exponent", "stdDeviation",
	"edgeMode", "dx", "dy", "radius", "baseFrequency", "numOctaves", "seed", "stitchTiles", "scale",
	"xChannelSelector", "yChannelSelector", "order", "kernelMatrix", "divisor", "bias", "targetX", "targetY",
	"kernelUnitLength", "preserveAlpha", "surfaceScale", "specularConstant", "specularExponent",
	"diffuseConstant", "azimuth", "elevation", "z", "pointsAtX", "pointsAtY", "pointsAtZ",
	"limitingConeAngle",
)

func setOf(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// localURL is a url() to an element of the file itself: url(#id), quoted or not.
var localURL = regexp.MustCompile(`(?i)url\(\s*(?:#[\w.:-]*|"#[\w.:-]*"|'#[\w.:-]*')\s*\)`)

// cssLoads are CSS constructs that load something other than through url(), or hide what they do.
var cssLoads = []string{"javascript:", "expression(", "@import", "image-set(", "image(", "src(", `\`}

// entityDecl is a simple internal general entity in a DOCTYPE (drawing apps declare namespaces so).
var entityDecl = regexp.MustCompile(`<!ENTITY\s+([A-Za-z_][\w.-]*)\s+(?:"([^"&<%]*)"|'([^'&<%]*)')\s*>`)

// safeRefs reports whether a value refers to nothing outside the file. Presentation attributes (fill,
// mask, filter…) are parsed as CSS by browsers just like style, so every value gets the same check: no
// CSS escape (it could spell url( in disguise), no @import, image-set(), image() or src(), and every url() is
// url(#id).
func safeRefs(v string) bool {
	lower := strings.ToLower(v)
	for _, bad := range cssLoads {
		if strings.Contains(lower, bad) {
			return false
		}
	}
	return strings.Count(lower, "url(") == len(localURL.FindAllStringIndex(v, -1))
}

// keepAttr returns the name an attribute is written with, or false to drop it.
func keepAttr(a xml.Attr) (string, bool) {
	switch {
	case a.Name.Space == "" && svgAttrs[a.Name.Local]:
		if a.Name.Local == "href" && !strings.HasPrefix(a.Value, "#") {
			return "", false
		}
		return a.Name.Local, safeRefs(a.Value)
	case a.Name.Space == xlinkNS && a.Name.Local == "href":
		return "xlink:href", strings.HasPrefix(a.Value, "#")
	case a.Name.Space == xmlNS && a.Name.Local == "space":
		return "xml:space", true
	}
	return "", false
}

var (
	textEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	attrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
)

// SanitizeSVG returns src with scripts, event handlers and every other active part dropped, for a file served
// outside the media store (the admin's brand images). A file that is not a plain SVG is ErrUnsupported.
func SanitizeSVG(src []byte) ([]byte, error) {
	out, _, _, err := sanitizeSVG(src)
	return out, err
}

// sanitizeSVG returns the sanitised file and its size in pixels: from the viewBox, else from plain
// width and height attributes (0 when unknown). A file that is not well-formed XML with an <svg> root in
// the SVG namespace (or none) is ErrUnsupported.
func sanitizeSVG(src []byte) (out []byte, w, h int, err error) {
	d := xml.NewDecoder(bytes.NewReader(src))
	d.Strict = true
	var b bytes.Buffer
	var (
		depth   int  // current element depth
		skip    int  // depth of the dropped element being skipped (0: none)
		open    bool // a start tag is written without its ">" yet
		seen    bool // the root element was read
		inStyle int  // depth of the <style> being collected (0: none)
		styleOK bool
		style   bytes.Buffer // the <style> start tag and text, written at its end if safe
	)
	closeOpen := func() {
		if open {
			b.WriteByte('>')
			open = false
		}
	}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil || b.Len() > MaxSize {
			return nil, 0, 0, ErrUnsupported
		}
		switch t := tok.(type) {
		case xml.Directive:
			if !seen {
				if d.Entity, err = svgEntities(t, src); err != nil {
					return nil, 0, 0, err
				}
			}
		case xml.StartElement:
			depth++
			if depth > maxSVGDepth {
				return nil, 0, 0, ErrUnsupported
			}
			if !seen {
				if t.Name.Local != "svg" || (t.Name.Space != svgNS && t.Name.Space != "") {
					return nil, 0, 0, ErrUnsupported
				}
				seen = true
				w, h = svgSize(t.Attr)
			}
			if skip > 0 {
				continue
			}
			if (t.Name.Space != svgNS && t.Name.Space != "") || !svgElements[t.Name.Local] || inStyle > 0 {
				skip = depth
				if inStyle > 0 {
					styleOK = false // an element inside <style> drops the style
				}
				continue
			}
			tag := &b
			if t.Name.Local == "style" {
				inStyle, styleOK, tag = depth, true, &style
				style.Reset()
			} else {
				closeOpen()
			}
			tag.WriteString("<" + t.Name.Local)
			if depth == 1 {
				tag.WriteString(` xmlns="` + svgNS + `" xmlns:xlink="` + xlinkNS + `"`)
			}
			for _, a := range t.Attr {
				if name, ok := keepAttr(a); ok {
					tag.WriteString(" " + name + `="` + attrEscaper.Replace(a.Value) + `"`)
				}
			}
			if inStyle == depth {
				style.WriteByte('>')
			} else {
				open = true
			}
		case xml.EndElement:
			end := depth // the depth of the element it closes
			depth--
			if skip > 0 {
				if end == skip {
					skip = 0
				}
				continue
			}
			if inStyle == end {
				inStyle = 0
				text := style.String()
				if styleOK && safeRefs(text) {
					closeOpen()
					b.WriteString(text + "</style>")
				}
				continue
			}
			if open {
				b.WriteString("/>")
				open = false
			} else {
				b.WriteString("</" + t.Name.Local + ">")
			}
		case xml.CharData:
			switch {
			case skip > 0 || depth == 0:
			case inStyle > 0:
				style.WriteString(textEscaper.Replace(string(t)))
			default:
				closeOpen()
				b.WriteString(textEscaper.Replace(string(t)))
			}
		}
		// Comments and processing instructions are dropped.
	}
	if !seen {
		return nil, 0, 0, ErrUnsupported
	}
	return b.Bytes(), w, h, nil
}

// svgEntities reads the simple internal entities of a DOCTYPE. External entities are not read, so a
// reference to one fails to parse. The expansion of all references in src must fit MaxSize.
func svgEntities(dir xml.Directive, src []byte) (map[string]string, error) {
	ents := map[string]string{}
	total := 0
	for _, m := range entityDecl.FindAllStringSubmatch(string(dir), 64) {
		v := m[2] + m[3]
		ents[m[1]] = v
		total += bytes.Count(src, []byte("&"+m[1]+";")) * len(v)
		if total > MaxSize {
			return nil, ErrUnsupported
		}
	}
	return ents, nil
}

// svgSize is the size from the root's viewBox, else from width and height in plain numbers or px.
func svgSize(attrs []xml.Attr) (w, h int) {
	var vb, aw, ah string
	for _, a := range attrs {
		if a.Name.Space != "" {
			continue
		}
		switch a.Name.Local {
		case "viewBox":
			vb = a.Value
		case "width":
			aw = a.Value
		case "height":
			ah = a.Value
		}
	}
	if f := strings.FieldsFunc(vb, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' }); len(f) == 4 {
		if w, h := svgLength(f[2]), svgLength(f[3]); w > 0 && h > 0 {
			return w, h
		}
	}
	if w, h := svgLength(strings.TrimSuffix(aw, "px")), svgLength(strings.TrimSuffix(ah, "px")); w > 0 && h > 0 {
		return w, h
	}
	return 0, 0
}

// svgLength parses a positive number rounded to a whole pixel (at least 1); anything else is 0.
func svgLength(s string) int {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || !(v > 0) || v > maxSVGSize {
		return 0
	}
	return max(1, int(math.Round(v)))
}

// processSVG sanitises a spooled SVG upload in the image slot: the file, its output and any entity
// expansion may each take up to 32 MB, which must not pile up beside an image decode.
func (s *Store) processSVG(ctx context.Context, f *os.File, size int64) (out []byte, w, h int, err error) {
	release, err := s.acquire(ctx)
	if err != nil {
		return nil, 0, 0, err
	}
	defer release()
	raw, err := readAll(f, size)
	if err != nil {
		return nil, 0, 0, err
	}
	return sanitizeSVG(raw)
}
