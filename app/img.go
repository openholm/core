package app

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"strings"

	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/theme"
)

// imgOpts are the options of an img call.
type imgOpts struct {
	eager, lazy bool
	alt         *string
	class       string
	sizes       string
}

func parseImgOpts(th theme.Handle, opts []string) imgOpts {
	var o imgOpts
	for _, opt := range opts {
		switch name, v, _ := strings.Cut(opt, "="); {
		case opt == "eager" || opt == "lcp":
			o.eager = true
		case opt == "lazy":
			o.lazy = true
		case name == "alt":
			o.alt = &v
		case name == "class":
			o.class = v
		case name == "sizes":
			o.sizes = v
		default:
			th.Warn("img-opt:"+opt, fmt.Sprintf("img: unknown option %q (eager, lcp, lazy, alt=…, class=…, sizes=…)", opt))
		}
	}
	return o
}

// imgFuncs builds the theme-bound img: {{ img REF "preset" [options] }}. REF is a resolved
// file (.Media, or a module's value) or a theme image (asset "images/hero.jpg", or the path). A raw media field value
// or pid cannot be read without the request: it prints nothing and warns once.
func (a *App) imgFuncs(th theme.Handle) template.FuncMap {
	return template.FuncMap{"img": func(v any, preset string, opts ...string) template.HTML {
		o := parseImgOpts(th, opts)
		switch x := v.(type) {
		case nil:
			return ""
		case *module.MediaRef:
			if x == nil {
				return ""
			}
			return a.imgMedia(th, x, preset, o)
		case module.MediaRef:
			return a.imgMedia(th, &x, preset, o)
		case string:
			if x == "" {
				return ""
			}
			if media.ValidPID(x) {
				th.Warn("img-pid", `img: a pid is not resolved; use img (.Media "<pid>") "preset"`)
				return ""
			}
			return a.imgAsset(th, x, preset, o)
		case map[string]any:
			th.Warn("img-raw", `img: a media field value is not resolved; use img (.Media .Data.field) "preset" or the module's resolved value`)
			return ""
		default:
			th.Warn(fmt.Sprintf("img-type:%T", v), fmt.Sprintf("img: cannot show a %T", v))
			return ""
		}
	}}
}

// imgMedia prints a resolved file through preset.
func (a *App) imgMedia(th theme.Handle, r *module.MediaRef, preset string, o imgOpts) template.HTML {
	if !media.IsPicture(r.Kind) {
		th.Warn("img-kind:"+r.Kind, fmt.Sprintf("img: a %s file is not an image", r.Kind))
		return ""
	}
	set, ok := srcsetOf(r, preset)
	if !ok {
		th.Warn("img-preset:"+preset, fmt.Sprintf("img: preset %q is not one of the site's", preset))
		return ""
	}
	var dark *media.ImgSet
	if r.Dark != nil && media.IsPicture(r.Dark.Kind) {
		if ds, ok := srcsetOf(r.Dark, preset); ok {
			d := toImgSet(ds)
			dark = &d
		}
	}
	at := media.ImgAttrs{Alt: r.Alt, Class: o.class, Sizes: o.sizes, Color: r.Color}
	if o.alt != nil {
		at.Alt = *o.alt
	}
	// A forced lazy image never takes the page's first-image priority.
	if !o.lazy {
		at.Eager = r.Page.Eager(r.LCP || o.eager)
	}
	return media.ImgHTML(toImgSet(set), dark, at)
}

// srcsetOf is r through preset; a value built by hand (no Srcset) shows its original.
func srcsetOf(r *module.MediaRef, preset string) (module.MediaSrcset, bool) {
	if r.Srcset == nil {
		return module.MediaSrcset{Src: module.MediaVariant{URL: r.URL, Width: r.Width, Height: r.Height}}, true
	}
	return r.Srcset(preset)
}

// imgAsset prints a theme image (a path under assets/, or its /_assets/ URL) through preset. It is lazy unless an
// option says otherwise, and takes no part in the first-image priority.
func (a *App) imgAsset(th theme.Handle, ref, preset string, o imgOpts) template.HTML {
	t := theme.ThemeOf(th)
	if t == nil {
		return ""
	}
	p := ref
	if strings.HasPrefix(ref, "/") {
		var ok bool
		if p, ok = t.AssetSource(ref); !ok {
			th.Warn("img-url:"+ref, fmt.Sprintf("img: %q is not a theme file", ref))
			return ""
		}
	}
	pr, ok := a.sitePresets(t.Manifest.ID)[preset]
	if !ok {
		th.Warn("img-preset:"+preset, fmt.Sprintf("img: preset %q is not one of the site's", preset))
		return ""
	}
	at := media.ImgAttrs{Class: o.class, Sizes: o.sizes, Eager: o.eager && !o.lazy}
	if o.alt != nil {
		at.Alt = *o.alt
	}
	set, err := a.themeImageSet(context.Background(), t, p, preset, pr)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		th.Warn("img-asset:"+p, fmt.Sprintf("img: theme has no image %q", p))
		return ""
	case err != nil:
		// Not a JPEG, PNG or WebP within the limits (an SVG): shown as is, without a known size.
		th.Warn("img-asset:"+p, fmt.Sprintf("img: theme image %q has no preset variants (%v); shown as is", p, err))
		url, ok := t.AssetURL(p)
		if !ok {
			url = "/_assets/" + p
		}
		url = "/_assets/" + escapeSegments(strings.TrimPrefix(url, "/_assets/"))
		return media.ImgHTML(media.ImgSet{Src: media.ImgSize{URL: url}}, nil, at)
	}
	return media.ImgHTML(set, nil, at)
}
