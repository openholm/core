package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"openholm.com/core/theme"
)

// variant is one file to build: a preset at a size, and where it is kept.
type variant struct {
	p    theme.Preset
	size int
	path string
	// prune removes the files of the same size with another hash beside it: older originals or focal points.
	prune bool
}

// name is the variant's file below its file's cache directory, <presetDir>/<size>.<hash8>.<ext>, as it is recorded
// when the variant is in the bucket.
func (v variant) name() string {
	return filepath.Base(filepath.Dir(v.path)) + "/" + filepath.Base(v.path)
}

// flightTimeout is how long a flight may take, its wait for the image slot included: a read that stalls must not keep
// the slot, and the requests that wait for it.
const flightTimeout = 2 * time.Minute

// flight is an on-demand build or fetch that others for the same file wait on.
type flight struct {
	done chan struct{}
	err  error
}

// SetCacheDir sets the directory of the variants, <DataDir>/cache/media: rebuildable, never backed up.
func (s *Store) SetCacheDir(dir string) { s.cacheDir = dir }

// VariantHash is the hash8 of a variant's URL: the first 8 hex digits of the SHA-256 of the original's sha256, the
// preset, the size and the focal point. A new original or focal point gives a new URL, so a variant is immutable.
func VariantHash(sha string, p theme.Preset, size int, fx, fy float64) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\n%s\n%d\n%.4f,%.4f", sha, p, size, fx, fy))
	return hex.EncodeToString(sum[:4])
}

// presetDir names a preset's directory by its canonical string, so a preset changed under the same name is apart.
func presetDir(p theme.Preset) string {
	sum := sha256.Sum256([]byte(p.String()))
	return hex.EncodeToString(sum[:4])
}

// variantName is the file name of a variant: <size>.<hash8>.<ext>.
func variantName(src Source, p theme.Preset, size int) string {
	return strconv.Itoa(size) + "." + VariantHash(src.SHA256, p, size, src.FocalX, src.FocalY) + "." + p.Ext()
}

// currentVariant returns the size of the variant file called name in p's directory, and whether it is one of it's
// current variants: of a size p has and of today's hash.
func currentVariant(it Item, p theme.Preset, name string) (size int, ok bool) {
	sizeStr, _, _ := strings.Cut(name, ".")
	size, err := strconv.Atoi(sizeStr)
	return size, err == nil && p.HasSize(size, it.Width, it.Height) && name == variantName(it.source(nil), p, size)
}

// byPresetDir is presets by their directory names.
func byPresetDir(presets map[string]theme.Preset) map[string]theme.Preset {
	out := make(map[string]theme.Preset, len(presets))
	for _, p := range presets {
		out[presetDir(p)] = p
	}
	return out
}

// VariantURL is the address of the variant of preset name at size (one of the preset's Widths) on the file's site:
// /_media/<pid>/v/<preset>/<size>.<hash8>.<ext>.
func (it Item) VariantURL(name string, p theme.Preset, size int) string {
	return "/_media/" + it.PID + "/v/" + name + "/" + variantName(it.source(nil), p, size)
}

// ThemeImageName is the <size>.<hash8>.<ext> of a variant of a theme file (focal point in the centre).
func ThemeImageName(src Source, p theme.Preset, size int) string { return variantName(src, p, size) }

// source is the original of it as a variant source; s opens it (nil: only its description is needed).
func (it Item) source(s *Store) Source {
	src := Source{MIME: it.MIME, Size: it.Size, SHA256: it.SHA256, Width: it.Width, Height: it.Height, FocalX: it.FocalX, FocalY: it.FocalY}
	if s != nil {
		src.Open = func(ctx context.Context) (io.ReadCloser, error) { return s.Open(ctx, it) }
	}
	if it.Kind != KindImage {
		src.MIME = "" // only JPEG, PNG and WebP images have variants
	}
	return src
}

// Built-in presets the background build makes at one size only: the one the admin and the page head ask for.
const (
	AdminThumb = "admin-thumb"
	Social     = "social"
)

// PrimarySize is the size of a preset used on its own (src, a thumbnail, a social image): the largest srcset size
// up to the preset's width (its height for a height-only preset), else the smallest; 0 when the file has none.
func PrimarySize(p theme.Preset, w, h int) int {
	base := p.W
	if base == 0 {
		base = p.H
	}
	size := 0
	for _, s := range p.Widths(w, h) {
		if s <= base || size == 0 {
			size = s
		}
	}
	return size
}

// variantFor is where the variant of it at size, one of the preset's srcset sizes for it, is kept.
func (s *Store) variantFor(it Item, p theme.Preset, size int) (variant, error) {
	if s.cacheDir == "" || !it.source(nil).variantable() || !p.HasSize(size, it.Width, it.Height) {
		return variant{}, ErrNoVariant
	}
	path := filepath.Join(s.cacheDir, it.PID, presetDir(p), variantName(it.source(nil), p, size))
	return variant{p: p, size: size, path: path, prune: true}, nil
}

// Variant returns the variant of it for the preset at size (one of its Widths), making it now when it is not there
// (ensureVariant). key is the file's path below the cache dir. ErrNoVariant: the file has no variants or the preset no
// such size.
func (s *Store) Variant(ctx context.Context, it Item, p theme.Preset, size int) (key string, err error) {
	v, err := s.variantFor(it, p, size)
	if err != nil {
		return "", err
	}
	if err := s.ensureVariant(ctx, it, v); err != nil {
		return "", err
	}
	rel, err := filepath.Rel(s.cacheDir, v.path)
	return filepath.ToSlash(rel), err
}

// BuildFile makes the variant of src for the preset at size (one of its Widths) at path unless it is there,
// like Variant: for the theme's images.
func (s *Store) BuildFile(ctx context.Context, src Source, p theme.Preset, size int, path string) error {
	if !src.variantable() || !p.HasSize(size, src.Width, src.Height) {
		return ErrNoVariant
	}
	return s.once(ctx, path, func(ctx context.Context) error {
		return s.build(ctx, src, []variant{{p: p, size: size, path: path}}, MethodOnDemand)
	})
}

// ensureVariant makes the variant v of it unless its file exists: one that is in the bucket is fetched, any other is
// built (WebP method 2; the request waits for the image slot, never encodes beside another).
func (s *Store) ensureVariant(ctx context.Context, it Item, v variant) error {
	return s.once(ctx, v.path, func(ctx context.Context) error {
		if fetched, err := s.fetchRecorded(ctx, it, v); fetched || err != nil {
			return err
		}
		if err := s.build(ctx, it.source(s), []variant{v}, MethodOnDemand); err != nil {
			return err
		}
		s.builtSome(it, v)
		return nil
	})
}

// once calls fn, which makes the file at path, unless the file exists. Requests for the same file wait for one call.
// The call goes on when the request that started it leaves: the others, and the next visitor, use the file. It ends after
// flightTimeout; work on the pixels is not cut off. A panic in fn becomes the error of the call, as in build.
func (s *Store) once(ctx context.Context, path string, fn func(ctx context.Context) error) error {
	if fileExists(path) {
		return nil
	}
	s.flightMu.Lock()
	f, ok := s.flights[path]
	if !ok {
		f = &flight{done: make(chan struct{})}
		s.flights[path] = f
		go func() {
			defer func() {
				if p := recover(); p != nil {
					slog.Error("media: making a variant panicked", "path", path, "panic", p, "stack", string(debug.Stack()))
					f.err = fmt.Errorf("media: making a variant panicked: %v", p)
				}
				s.flightMu.Lock()
				delete(s.flights, path)
				s.flightMu.Unlock()
				close(f.done)
			}()
			f.err = withFileTimeout(context.WithoutCancel(ctx), s.flightTimeout, fn)
		}()
	}
	s.flightMu.Unlock()
	select {
	case <-f.done:
		return f.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// build makes the variants in todo that do not exist yet, from one decode of src per hold of the image slot. It
// lets the slot go after an encode when someone waits for it, then takes it again for the rest.
// A panic in a decoder, draw or the encoder becomes an error: one bad image must not take the server down (the
// build runs off the request's goroutine, and the start scan would meet the same file after every restart).
func (s *Store) build(ctx context.Context, src Source, todo []variant, method int) (err error) {
	defer func() {
		if p := recover(); p != nil {
			slog.Error("media: variant build panicked", "panic", p, "stack", string(debug.Stack()))
			err = imageError{fmt.Errorf("media: variant build panicked: %v", p)}
		}
	}()
	for len(todo) > 0 {
		if todo, err = s.buildOnce(ctx, src, todo, method); err != nil {
			return err
		}
	}
	return nil
}

// buildOnce is one hold of the slot; the slot is given back however the work ends, a panic included.
func (s *Store) buildOnce(ctx context.Context, src Source, todo []variant, method int) ([]variant, error) {
	release, err := s.acquire(ctx)
	if err != nil {
		return todo, err
	}
	defer release()
	return s.buildHeld(ctx, src, todo, method)
}

// keepDecoded is the most memory a decoded original may keep while variants are encoded from it; a larger one is
// dropped before each encode and decoded again for the next variant, so a decode and an encode never add up.
const keepDecoded = 16 << 20

// buildHeld is build's work inside one hold of the slot; it returns what is left.
func (s *Store) buildHeld(ctx context.Context, src Source, todo []variant, method int) ([]variant, error) {
	var m image.Image
	keep := int64(src.Width)*int64(src.Height)*4 <= keepDecoded
	for len(todo) > 0 {
		if err := ctx.Err(); err != nil {
			return todo, err
		}
		v := todo[0]
		if fileExists(v.path) {
			todo = todo[1:]
			continue
		}
		if m == nil {
			var err error
			if m, err = decodeSource(ctx, src); err != nil {
				return todo, err
			}
		}
		px, err := render(m, src, v.p, v.size)
		if err != nil {
			return todo, imageError{err}
		}
		if !keep {
			m = nil
		}
		if err := s.writeVariant(ctx, src, px, v, method); err != nil {
			return todo, err
		}
		todo = todo[1:]
		if s.waiting.Load() > 0 {
			break
		}
	}
	return todo, nil
}

// writeVariant encodes and keeps one variant from its pixels. A result larger than an original of the same
// format is replaced by the original's bytes, but only when the variant shows the whole original: a
// fill crop keeps its aspect.
func (s *Store) writeVariant(ctx context.Context, src Source, px *image.RGBA, v variant, method int) error {
	out, err := s.encodeVariant(px, v.p, method)
	if err != nil {
		return imageError{err}
	}
	whole := cropFor(v.p, src.Width, src.Height, src.FocalX, src.FocalY) == image.Rect(0, 0, src.Width, src.Height)
	if whole && v.p.MIME() == src.MIME && int64(len(out)) > src.Size {
		if out, err = readSource(ctx, src); err != nil {
			return err
		}
	}
	if err := writeAtomic(v.path, out); err != nil {
		return fmt.Errorf("media: keep variant: %w", err)
	}
	if v.prune {
		pruneSiblings(v.path)
	}
	return nil
}

// readSource reads the whole original (only ever one smaller than a variant just made).
func readSource(ctx context.Context, src Source) ([]byte, error) {
	rc, err := src.Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("media: open original: %w", err)
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, src.Size+1))
	if err != nil {
		return nil, fmt.Errorf("media: read original: %w", err)
	}
	if int64(len(b)) != src.Size {
		return nil, imageError{fmt.Errorf("media: read original: original is %d bytes, its row says %d", len(b), src.Size)}
	}
	return b, nil
}

// pruneSiblings removes the variants of the same size with another hash beside path.
func pruneSiblings(path string) {
	dir, name := filepath.Split(path)
	size, _, _ := strings.Cut(name, ".")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if n := e.Name(); n != name && strings.HasPrefix(n, size+".") {
			os.Remove(filepath.Join(dir, n))
		}
	}
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// writeAtomic writes body to p through a temp file in the same directory and a rename, so a reader never sees a
// partial file.
func writeAtomic(p string, body []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, 0o644)
	}
	if err == nil {
		err = os.Rename(tmp, p)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
