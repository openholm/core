package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"openholm.com/core/media"
	"openholm.com/core/theme"
)

// themeImagePrefix starts the URL of a theme image built through a preset:
// /_assets/_img/<preset>/<size>.<hash8>/<asset path>.<ext>, e.g. /_assets/_img/card/600.1a2b3c4d/images/hero.jpg.webp.
const themeImagePrefix = "/_assets/_img/"

// themeImages remembers what was read of the theme files used as image sources.
type themeImages struct {
	mu    sync.Mutex
	files map[string]themeImage // by absolute path
}

// themeImage is a theme file as a variant source, valid while its size and time stay.
type themeImage struct {
	size  int64
	mtime time.Time
	src   media.Source
}

// themeImageSource returns the theme file p (a path under assets/) as a variant source. It is read again when it
// changed; a file that is not a JPEG, PNG or WebP within the upload's limits is media.ErrNoVariant.
func (a *App) themeImageSource(ctx context.Context, t *theme.Theme, p string) (media.Source, error) {
	if p == "" || !fs.ValidPath(p) {
		return media.Source{}, fs.ErrNotExist
	}
	root := filepath.Join(t.Dir, "assets")
	open := func(context.Context) (io.ReadCloser, error) { return os.OpenInRoot(root, filepath.FromSlash(p)) }
	f, err := os.OpenInRoot(root, filepath.FromSlash(p))
	if err != nil {
		return media.Source{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return media.Source{}, err
	}
	if !st.Mode().IsRegular() {
		return media.Source{}, fs.ErrNotExist
	}
	if st.Size() > media.MaxSize {
		// Never hashed or decoded: the same limit as an upload.
		t.Warn("img-size:"+p, fmt.Sprintf("image %q is over 32 MB; it gets no preset variants", p))
		return media.Source{}, media.ErrTooLarge
	}
	key := filepath.Join(root, filepath.FromSlash(p))
	a.themeImgs.mu.Lock()
	ti, ok := a.themeImgs.files[key]
	a.themeImgs.mu.Unlock()
	if ok && ti.size == st.Size() && ti.mtime.Equal(st.ModTime()) {
		return ti.src, nil
	}
	mime, w, h, err := media.ProbeImage(ctx, f)
	if err != nil {
		return media.Source{}, err
	}
	sum := sha256.New()
	if _, err := io.Copy(sum, io.NewSectionReader(f, 0, st.Size())); err != nil {
		return media.Source{}, err
	}
	src := media.Source{MIME: mime, Size: st.Size(), SHA256: hex.EncodeToString(sum.Sum(nil)), Width: w, Height: h,
		FocalX: 0.5, FocalY: 0.5, Open: open}
	a.themeImgs.mu.Lock()
	if a.themeImgs.files == nil {
		a.themeImgs.files = map[string]themeImage{}
	}
	a.themeImgs.files[key] = themeImage{size: st.Size(), mtime: st.ModTime(), src: src}
	a.themeImgs.mu.Unlock()
	return src, nil
}

// themeImageSet is the theme file p through preset name: the URLs of its srcset, for img. Nothing is built.
func (a *App) themeImageSet(ctx context.Context, t *theme.Theme, p, name string, pr theme.Preset) (media.ImgSet, error) {
	src, err := a.themeImageSource(ctx, t, p)
	if err != nil {
		return media.ImgSet{}, err
	}
	return media.PresetSet(pr, src.Width, src.Height, func(size int) string { return themeImageAddr(src, p, name, pr, size) }), nil
}

// themeImageAddr is /_assets/_img/<preset>/<size>.<hash8>/<p>.<ext>, p escaped per segment.
func themeImageAddr(src media.Source, p, name string, pr theme.Preset, size int) string {
	file := media.ThemeImageName(src, pr, size) // <size>.<hash8>.<ext>
	return themeImagePrefix + name + "/" + strings.TrimSuffix(file, "."+pr.Ext()) + "/" + escapeSegments(p) + "." + pr.Ext()
}

// escapeSegments escapes each segment of a slash-separated path for a URL; the slashes stay.
func escapeSegments(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// themeImageFile is what a themeImagePrefix URL names in one theme.
type themeImageFile struct {
	path string // under assets/
	src  media.Source
	pr   theme.Preset
	size int
	name string // of the built variant: <size>.<hash8>.<ext>
}

// findThemeImage looks a themeImagePrefix URL up in theme t: only a preset of its sites, a size of its srcset for
// that file and the file's current hash count.
func (a *App) findThemeImage(r *http.Request, t *theme.Theme) (themeImageFile, bool) {
	rest := strings.TrimPrefix(r.URL.Path, themeImagePrefix)
	name, rest, _ := strings.Cut(rest, "/")
	sizeHash, file, _ := strings.Cut(rest, "/")
	pr, ok := a.sitePresets(t.Manifest.ID)[name]
	if !ok || !strings.HasSuffix(file, "."+pr.Ext()) {
		return themeImageFile{}, false
	}
	p := strings.TrimSuffix(file, "."+pr.Ext())
	src, err := a.themeImageSource(r.Context(), t, p)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, media.ErrNoVariant) && !errors.Is(err, media.ErrUnsupported) &&
			!errors.Is(err, media.ErrTooManyPixels) && !errors.Is(err, media.ErrTurnTooLarge) && !errors.Is(err, media.ErrTooLarge) {
			slog.ErrorContext(r.Context(), "theme image", "theme", t.Manifest.ID, "path", p, "err", err)
		}
		return themeImageFile{}, false
	}
	sizeStr, _, _ := strings.Cut(sizeHash, ".")
	size, err := strconv.Atoi(sizeStr)
	want := media.ThemeImageName(src, pr, size)
	if err != nil || !pr.HasSize(size, src.Width, src.Height) || want != sizeHash+"."+pr.Ext() {
		return themeImageFile{}, false
	}
	return themeImageFile{path: p, src: src, pr: pr, size: size, name: want}, true
}

// serveThemeImage answers a themeImagePrefix URL from the first theme of ts that has it; the variant is built on
// demand and kept in <DataDir>/cache/themeimg.
func (a *App) serveThemeImage(w http.ResponseWriter, r *http.Request, ts []*theme.Theme) {
	for _, t := range ts {
		a.refreshAssets(t)
		img, ok := a.findThemeImage(r, t)
		if !ok {
			continue
		}
		dst := filepath.Join(a.cfg.DataDir, "cache", "themeimg", t.Manifest.ID, img.name)
		if err := a.media.BuildFile(r.Context(), img.src, img.pr, img.size, dst); err != nil {
			if r.Context().Err() == nil {
				slog.ErrorContext(r.Context(), "theme image", "theme", t.Manifest.ID, "path", img.path, "err", err)
				w.Header().Set("Cache-Control", "no-store")
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
			return
		}
		hash := strings.Split(img.name, ".")[1]
		h := http.Header{"Cache-Control": {media.CacheVariant}, "ETag": {`"` + hash + `"`}}
		media.ServeFile(w, r, dst, img.pr.MIME(), h)
		return
	}
	http.NotFound(w, r)
}

// themeImageExts are the extensions of the theme files purgeThemeImages reads as image sources.
var themeImageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true}

// purgeThemeImages removes from <DataDir>/cache/themeimg what no installed theme's image, preset or size names any
// more: a theme that is gone, an image that changed or went, a preset that changed. A built file is named
// by the hash of everything it is made of, so the current names are computed, not guessed; what is removed is
// rebuilt when asked for.
func (a *App) purgeThemeImages(ctx context.Context) {
	root := filepath.Join(a.cfg.DataDir, "cache", "themeimg")
	ents, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range ents {
		dir := filepath.Join(root, e.Name())
		t := a.themes()[e.Name()]
		if t == nil || !e.IsDir() {
			if err := os.RemoveAll(dir); err != nil {
				slog.Warn("theme image purge", "path", dir, "err", err)
			}
			continue
		}
		want, err := a.themeImageNames(ctx, t)
		if err != nil {
			slog.Warn("theme image purge", "theme", t.Manifest.ID, "err", err)
			continue
		}
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range files {
			if info, err := f.Info(); want[f.Name()] || (strings.HasPrefix(f.Name(), ".tmp-") && err == nil && time.Since(info.ModTime()) < time.Hour) {
				continue
			}
			if err := os.RemoveAll(filepath.Join(dir, f.Name())); err != nil {
				slog.Warn("theme image purge", "path", f.Name(), "err", err)
			}
		}
	}
}

// themeImageNames are the names of every theme image of t its sites' presets can build now.
func (a *App) themeImageNames(ctx context.Context, t *theme.Theme) (map[string]bool, error) {
	want := map[string]bool{}
	presets := a.sitePresets(t.Manifest.ID)
	assets := filepath.Join(t.Dir, "assets")
	err := filepath.WalkDir(assets, func(p string, de fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return errors.Join(err, ctx.Err())
		}
		if !de.Type().IsRegular() || !themeImageExts[strings.ToLower(filepath.Ext(p))] {
			return nil
		}
		rel, err := filepath.Rel(assets, p)
		if err != nil {
			return err
		}
		src, err := a.themeImageSource(ctx, t, filepath.ToSlash(rel))
		if err != nil {
			return nil // not a usable image: nothing is built from it
		}
		for _, pr := range presets {
			for _, size := range pr.Widths(src.Width, src.Height) {
				want[media.ThemeImageName(src, pr, size)] = true
			}
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return want, err
}
