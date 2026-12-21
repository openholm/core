package media

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"

	"github.com/gen2brain/webp"
	"golang.org/x/image/draw"
	"golang.org/x/image/math/f64"

	"openholm.com/core/theme"
)

// WebP encoder methods: the background build (core.variants) takes its time for smaller files, a request
// waiting for its variant does not.
const (
	MethodBackground = 4
	MethodOnDemand   = 2
)

// scaleTmpBudget caps the temporary buffer of draw's separable scaler (dw·sh·32 bytes). A larger resize takes
// the same CatmullRom kernel through Transform, which needs no buffer but more time (memory budget).
var scaleTmpBudget = 32 << 20

// ErrNoVariant is a file that has no variants (not a JPEG, PNG or WebP image, or of unknown size) or a size
// its preset does not offer for it.
var ErrNoVariant = errors.New("media: no such variant")

// Source is an image to build variants from: a stored original or a theme file.
type Source struct {
	MIME           string // image/jpeg, image/png or image/webp
	Size           int64  // bytes
	SHA256         string // hex
	Width, Height  int
	FocalX, FocalY float64 // 0…1; fill keeps this point in view
	Open           func(ctx context.Context) (io.ReadCloser, error)
}

// ProbeImage reads the type and size of an image from its header, refusing what an upload refuses (over the
// pixel cap or the decode budget) before any pixel is decoded. A file that is not a JPEG, PNG or WebP is
// ErrNoVariant.
func ProbeImage(ctx context.Context, f io.ReaderAt) (mime string, w, h int, err error) {
	var head [4096]byte
	n, err := f.ReadAt(head[:], 0)
	if err != nil && err != io.EOF {
		return "", 0, 0, err
	}
	kind, mime, err := detect(head[:n])
	if err != nil || kind != KindImage {
		return "", 0, 0, ErrNoVariant
	}
	cfg, err := checkConfig(ctx, f, mime)
	if err != nil {
		return "", 0, 0, err
	}
	return mime, cfg.Width, cfg.Height, nil
}

// variantable reports whether src can have variants: a JPEG, PNG or WebP of known size within the pixel cap.
func (src Source) variantable() bool {
	switch src.MIME {
	case "image/jpeg", "image/png", "image/webp":
	default:
		return false
	}
	return src.Width > 0 && src.Height > 0 && int64(src.Width)*int64(src.Height) <= MaxPixels
}

// imageError is a build that failed on the image itself (it cannot be decoded, or a variant of it encoded): trying
// again gives the same. An original that cannot be read and a variant that cannot be kept are not one.
type imageError struct{ error }

func (e imageError) Unwrap() error { return e.error }

// sourceReader reads an original. err is what kept it from being read, which a decoder may report as a broken image.
type sourceReader struct {
	rc  io.ReadCloser
	err error
}

func (r *sourceReader) Read(p []byte) (int, error) {
	n, err := r.rc.Read(p)
	if err != nil && err != io.EOF && r.err == nil {
		r.err = err
	}
	return n, err
}

// decodeSource reads and decodes src. The caller holds the image slot.
func decodeSource(ctx context.Context, src Source) (image.Image, error) {
	if err := refuseHeavyWebP(ctx, src); err != nil {
		return nil, err
	}
	rc, err := src.Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("media: open original: %w", err)
	}
	defer rc.Close()
	body := &sourceReader{rc: rc}
	r := bufio.NewReader(io.LimitReader(body, MaxSize))
	var m image.Image
	switch src.MIME {
	case "image/jpeg":
		m, err = jpeg.Decode(r)
	case "image/png":
		m, err = png.Decode(r)
	case "image/webp":
		m, err = decodeWebP(r) // limited-range YCbCr handled as on upload
	default:
		return nil, ErrNoVariant
	}
	if err != nil && body.err != nil {
		return nil, fmt.Errorf("media: read original: %w", body.err)
	}
	if err != nil {
		return nil, imageError{fmt.Errorf("media: decode original: %w", err)}
	}
	if b := m.Bounds(); b.Dx() != src.Width || b.Dy() != src.Height {
		return nil, imageError{fmt.Errorf("media: original is %dx%d, its row says %dx%d", b.Dx(), b.Dy(), src.Width, src.Height)}
	}
	return m, nil
}

// cropFor is the part of an ow×oh original the preset uses: for fill the largest rectangle of its aspect, centred
// on the focal point and kept inside the image; the whole image otherwise.
func cropFor(p theme.Preset, ow, oh int, fx, fy float64) image.Rectangle {
	if p.Op != "fill" {
		return image.Rect(0, 0, ow, oh)
	}
	cw := min(ow, int(math.Round(float64(oh)*float64(p.W)/float64(p.H))))
	ch := min(oh, int(math.Round(float64(cw)*float64(p.H)/float64(p.W))))
	cw, ch = max(cw, 1), max(ch, 1)
	clamp := func(v, lo, hi int) int { return max(lo, min(v, hi)) }
	x := clamp(int(math.Round(fx*float64(ow)-float64(cw)/2)), 0, ow-cw)
	y := clamp(int(math.Round(fy*float64(oh)-float64(ch)/2)), 0, oh-ch)
	return image.Rect(x, y, x+cw, y+ch)
}

// resample turns the crop sr of m into a dw×dh image with CatmullRom. A large shrink first halves with
// a 2×2 box while the half is still at least the target, so CatmullRom finishes on less than 2:1.
func resample(m image.Image, sr image.Rectangle, dw, dh int) *image.RGBA {
	sr = sr.Add(m.Bounds().Min)
	for sr.Dx() >= 2*dw && sr.Dy() >= 2*dh {
		half := image.NewRGBA(image.Rect(0, 0, sr.Dx()/2, sr.Dy()/2))
		// At exactly 2:1, bilinear samples between two pixels on each axis: a 2×2 box average.
		draw.ApproxBiLinear.Scale(half, half.Bounds(), m, sr, draw.Src, nil)
		m, sr = half, half.Bounds()
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	if dw*sr.Dy()*32 <= scaleTmpBudget {
		draw.CatmullRom.Scale(dst, dst.Bounds(), m, sr, draw.Src, nil)
		return dst
	}
	sx, sy := float64(dw)/float64(sr.Dx()), float64(dh)/float64(sr.Dy())
	s2d := f64.Aff3{sx, 0, -float64(sr.Min.X) * sx, 0, sy, -float64(sr.Min.Y) * sy}
	draw.CatmullRom.Transform(dst, s2d, m, sr, draw.Src, nil)
	return dst
}

// render makes the variant pixels of m for the preset at size.
func render(m image.Image, src Source, p theme.Preset, size int) (*image.RGBA, error) {
	dw, dh := p.Dims(size, src.Width, src.Height)
	if dw < 1 || dh < 1 {
		return nil, ErrNoVariant
	}
	return resample(m, cropFor(p, src.Width, src.Height, src.FocalX, src.FocalY), dw, dh), nil
}

// encodeVariant encodes m in the preset's format; method is the WebP method.
func (s *Store) encodeVariant(m *image.RGBA, p theme.Preset, method int) ([]byte, error) {
	if s.encodeHook != nil {
		defer s.encodeHook()()
	}
	var b bytes.Buffer
	var err error
	switch p.Format {
	case "webp":
		err = webp.Encode(&b, toNRGBA(m), webp.Options{Quality: p.Quality, Method: method})
	case "png":
		err = png.Encode(&b, toNRGBA(m))
	case "jpeg":
		err = jpeg.Encode(&b, onWhite(m), &jpeg.Options{Quality: p.Quality})
	default:
		err = fmt.Errorf("format %q", p.Format)
	}
	if err != nil {
		return nil, fmt.Errorf("media: encode %s: %w", p, err)
	}
	return b.Bytes(), nil
}

// toNRGBA reads premultiplied m as straight alpha, in place: an opaque image has the same bytes.
func toNRGBA(m *image.RGBA) *image.NRGBA {
	if !m.Opaque() {
		for i := 0; i < len(m.Pix); i += 4 {
			a := uint32(m.Pix[i+3])
			if a == 0 || a == 0xff {
				continue
			}
			for c := range 3 {
				m.Pix[i+c] = uint8(min(255, (uint32(m.Pix[i+c])*0xff+a/2)/a))
			}
		}
	}
	return &image.NRGBA{Pix: m.Pix, Stride: m.Stride, Rect: m.Rect}
}

// onWhite flattens m over white for a format without alpha.
func onWhite(m *image.RGBA) image.Image {
	if m.Opaque() {
		return m
	}
	out := image.NewRGBA(m.Rect)
	draw.Draw(out, out.Rect, image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(out, out.Rect, m, m.Rect.Min, draw.Over)
	return out
}
