package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/rendercache"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// imagePageKey is the context key of a request's *module.ImagePage.
type imagePageKey struct{}

// withImagePage gives every site request its own image state: the first image of a page loads eagerly.
func withImagePage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), imagePageKey{}, &module.ImagePage{})))
	})
}

func imagePageFrom(ctx context.Context) *module.ImagePage {
	p, _ := ctx.Value(imagePageKey{}).(*module.ImagePage)
	return p
}

// onceLog remembers what was logged, up to a cap (beyond it every message is logged).
type onceLog struct {
	mu   sync.Mutex
	seen map[string]struct{}
}

const maxOnceLog = 4096

// first reports whether key was not logged yet.
func (o *onceLog) first(key string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, ok := o.seen[key]; ok {
		return false
	}
	if o.seen == nil {
		o.seen = map[string]struct{}{}
	}
	if len(o.seen) < maxOnceLog {
		o.seen[key] = struct{}{}
	}
	return true
}

// mediaLookup is the core's module.MediaLookup.
type mediaLookup struct{ a *App }

func (l mediaLookup) Lookup(ctx context.Context, siteID int64, pid string) (module.MediaInfo, bool) {
	tagMedia(ctx, pid)
	it, err := l.a.media.Get(ctx, siteID, pid)
	if err != nil {
		if !errors.Is(err, media.ErrNotFound) {
			slog.ErrorContext(ctx, "media lookup", "site", siteID, "pid", pid, "err", err)
			rendercache.NoStore(ctx) // a page rendered without the file must not be kept
		}
		return module.MediaInfo{}, false
	}
	return l.a.mediaInfo(ctx, it, l.a.publicOf(ctx, it)), true
}

func (l mediaLookup) Variants(ctx context.Context, siteID int64, pid, preset string) (module.MediaSrcset, bool) {
	tagMedia(ctx, pid)
	it, err := l.a.media.Get(ctx, siteID, pid)
	if err != nil && !errors.Is(err, media.ErrNotFound) {
		slog.ErrorContext(ctx, "media lookup", "site", siteID, "pid", pid, "err", err)
		rendercache.NoStore(ctx)
	}
	if err != nil || it.Trashed() || !media.IsPicture(it.Kind) {
		return module.MediaSrcset{}, false
	}
	p, ok := l.a.presetsOfSite(ctx, siteID)[preset]
	if !ok {
		return module.MediaSrcset{}, false
	}
	return toSrcset(media.ItemSet(it, preset, p, l.a.publicOf(ctx, it))), true
}

func (l mediaLookup) Resolve(ctx context.Context, siteID int64, v any) *module.MediaRef {
	return l.a.resolveMedia(ctx, siteID, v)
}

// tagMedia records that the response of the request in ctx shows file pid: its change drops the page.
func tagMedia(ctx context.Context, pid string) {
	if media.ValidPID(pid) {
		rendercache.Tag(ctx, "media:"+pid)
	}
}

// publicOf are the public addresses of it for the page of the request in ctx. A preview loads everything from the core;
// when they cannot be read so does the page, which is not kept then.
func (a *App) publicOf(ctx context.Context, it media.Item) media.Public {
	if isPreview(ctx) {
		return media.Public{}
	}
	pub, err := a.media.PublicOf(ctx, it)
	if err != nil {
		slog.ErrorContext(ctx, "media: public addresses", "pid", it.PID, "err", err)
		rendercache.NoStore(ctx)
	}
	return pub
}

// mediaInfo describes it with its default alt texts, captions and poster; pub are its public addresses.
func (a *App) mediaInfo(ctx context.Context, it media.Item, pub media.Public) module.MediaInfo {
	alts, captions, err := a.media.Texts(ctx, it)
	if err != nil {
		slog.ErrorContext(ctx, "media lookup", "pid", it.PID, "err", err)
		rendercache.NoStore(ctx)
	}
	poster, err := a.media.PosterPID(ctx, it)
	if err != nil {
		slog.ErrorContext(ctx, "media lookup", "pid", it.PID, "err", err)
		rendercache.NoStore(ctx)
	}
	return module.MediaInfo{PID: it.PID, Kind: it.Kind, MIME: it.MIME, Name: it.Name, URL: it.URL(pub), Width: it.Width,
		Height: it.Height, Color: it.Color, FocalX: it.FocalX, FocalY: it.FocalY, Hidden: it.Hidden, Trashed: it.Trashed(),
		DefaultAlt: alts, Caption: captions, PosterPID: poster}
}

// presetsOfSite are the presets of site siteID's theme; the request's site is not looked up again.
func (a *App) presetsOfSite(ctx context.Context, siteID int64) map[string]theme.Preset {
	if s, ok := site.FromContext(ctx); ok && s.ID == siteID {
		return a.sitePresets(s.Theme)
	}
	s, err := a.sites.ByID(ctx, siteID)
	if err != nil {
		slog.WarnContext(ctx, "media: presets of a site", "site", siteID, "err", err)
		rendercache.NoStore(ctx)
		return a.basePresets
	}
	return a.sitePresets(s.Theme)
}

func toSrcset(s media.ImgSet) module.MediaSrcset {
	out := module.MediaSrcset{Src: module.MediaVariant(s.Src)}
	for _, v := range s.Srcset {
		out.Sizes = append(out.Sizes, module.MediaVariant(v))
	}
	return out
}

func toImgSet(s module.MediaSrcset) media.ImgSet {
	out := media.ImgSet{Src: media.ImgSize(s.Src)}
	for _, v := range s.Sizes {
		out.Srcset = append(out.Srcset, media.ImgSize(v))
	}
	return out
}

// warnMedia logs msg once per site, file and message.
func (a *App) warnMedia(ctx context.Context, siteID int64, pid, msg string) {
	if a.mediaWarned.first(fmt.Sprintf("%d/%s/%s", siteID, pid, msg)) {
		slog.WarnContext(ctx, msg, "site", siteID, "pid", pid)
	}
}

// resolveMedia turns a media field value, a pid or a resolved value into what img prints, for the request in ctx
// (module.MediaLookup.Resolve).
func (a *App) resolveMedia(ctx context.Context, siteID int64, v any) *module.MediaRef {
	switch x := v.(type) {
	case nil:
		return nil
	case *module.MediaRef:
		return x
	case module.MediaRef:
		return &x
	case string:
		return a.resolveFile(ctx, siteID, x, "")
	case map[string]any:
		pid, _ := x["id"].(string)
		alt, _ := x["alt"].(string)
		ref := a.resolveFile(ctx, siteID, pid, alt)
		if ref == nil {
			return nil
		}
		if d, ok := x["dark"].(map[string]any); ok {
			if dpid, _ := d["id"].(string); dpid != "" {
				ref.Dark = a.resolveFile(ctx, siteID, dpid, "")
			}
		}
		if lcp, _ := x["lcp"].(bool); lcp {
			ref.LCP = true
			ref.Page.MarkLCP()
		}
		return ref
	default:
		a.warnMedia(ctx, siteID, "", fmt.Sprintf("media: a %T is not a media field value", v))
		return nil
	}
}

// resolveFile resolves the site's file pid with the use's alt (else the default alt in the request language). The
// page is tagged with pid even when the file is missing, so its return shows at once.
func (a *App) resolveFile(ctx context.Context, siteID int64, pid, alt string) *module.MediaRef {
	if !media.ValidPID(pid) {
		a.warnMedia(ctx, siteID, "", fmt.Sprintf("media: %q is not a media id", pid))
		return nil
	}
	tagMedia(ctx, pid)
	it, err := a.media.Get(ctx, siteID, pid)
	switch {
	case errors.Is(err, media.ErrNotFound):
		a.warnMedia(ctx, siteID, pid, "media: no such file on the site; nothing rendered")
		return nil
	case err != nil:
		slog.ErrorContext(ctx, "media: resolve", "site", siteID, "pid", pid, "err", err)
		rendercache.NoStore(ctx) // a page rendered without the file must not be kept
		return nil
	case it.Trashed():
		a.warnMedia(ctx, siteID, pid, "media: file is in the trash; nothing rendered")
		return nil
	}
	pub := a.publicOf(ctx, it)
	ref := &module.MediaRef{MediaInfo: a.mediaInfo(ctx, it, pub), Alt: alt, Page: imagePageFrom(ctx)}
	if alt == "" {
		ref.Alt = inLocale(ctx, ref.DefaultAlt)
	}
	ref.Caption = inLocale(ctx, ref.MediaInfo.Caption)
	if ref.Kind == media.KindVideo && ref.PosterPID != "" {
		ref.Poster = a.resolveFile(ctx, siteID, ref.PosterPID, "")
	}
	presets := a.presetsOfSite(ctx, siteID)
	ref.Srcset = func(name string) (module.MediaSrcset, bool) {
		p, ok := presets[name]
		if !ok {
			return module.MediaSrcset{}, false
		}
		return toSrcset(media.ItemSet(it, name, p, pub)), true
	}
	return ref
}

// inLocale is the text of the request language, else of the site's default language (a default alt, a caption).
func inLocale(ctx context.Context, texts map[string]string) string {
	if t := texts[site.LocaleFrom(ctx)]; t != "" {
		return t
	}
	if s, ok := site.FromContext(ctx); ok {
		return texts[s.DefaultLocale]
	}
	return ""
}
