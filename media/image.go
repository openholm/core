package media

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"

	"github.com/gen2brain/webp"

	"openholm.com/core/theme"
)

// maxDecodeBytes caps the memory of decoded pixels: MaxPixels of 8-bit RGBA (memory budget). A 16-bit
// image therefore holds at most half as many pixels.
const maxDecodeBytes = MaxPixels * 4

// checkConfig reads the image header only and refuses an image whose decoding would not fit the budget.
func checkConfig(ctx context.Context, f io.ReaderAt, mime string) (image.Config, error) {
	if mime == "image/jpeg" {
		need, err := jpegDecodeBytes(ctx, f)
		if err != nil {
			return image.Config{}, err
		}
		if need > maxJPEGDecode {
			return image.Config{}, ErrTooManyPixels
		}
	}
	cfg, _, err := image.DecodeConfig(bufio.NewReader(io.NewSectionReader(f, 0, MaxSize)))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return image.Config{}, ErrUnsupported
	}
	px := int64(cfg.Width) * int64(cfg.Height)
	bpp := int64(4)
	switch cfg.ColorModel {
	case color.RGBA64Model, color.NRGBA64Model:
		bpp = 8
	}
	if px > MaxPixels || px*bpp > maxDecodeBytes {
		return image.Config{}, ErrTooManyPixels
	}
	if mime == "image/webp" && px > MaxHeavyWebPPixels && webpHeavy(io.NewSectionReader(f, 0, MaxSize)) {
		return image.Config{}, ErrTooManyPixels
	}
	return cfg, nil
}

// acquire takes the image slot: one decode or encode at a time, across uploads and variants, so they stay
// inside the memory budget. A caller that has to wait is counted in s.waiting until it gets the
// slot; waiters are served in arrival order. It gives up when ctx ends.
func (s *Store) acquire(ctx context.Context) (release func(), err error) {
	select {
	case s.slot <- struct{}{}:
		return s.held(), nil
	default:
	}
	s.waiting.Add(1)
	defer s.waiting.Add(-1)
	select {
	case s.slot <- struct{}{}:
		return s.held(), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// held is the release of a slot just taken.
func (s *Store) held() (release func()) {
	done := func() {}
	if s.slotHook != nil {
		done = s.slotHook()
	}
	return func() {
		done()
		<-s.slot
	}
}

// processImage checks and cleans a JPEG, PNG or WebP upload: the pixel cap from the header before any
// decoding, then, in the image slot, a full decode (a broken file is ErrUnsupported), the EXIF orientation
// applied, the metadata dropped and the image measured. out is the file to keep: re-encoded (JPEG q92,
// PNG lossless, WebP q92 or lossless as the original) only when the orientation turned it, else the
// original without its metadata.
func (s *Store) processImage(ctx context.Context, f *os.File, mime string) (out []byte, w, h int, colour string, err error) {
	cfg, err := checkConfig(ctx, f, mime)
	if err != nil {
		return nil, 0, 0, "", err
	}
	release, err := s.acquire(ctx)
	if err != nil {
		return nil, 0, 0, "", err
	}
	defer release()
	st, err := f.Stat()
	if err != nil {
		return nil, 0, 0, "", fmt.Errorf("media: read upload: %w", err)
	}
	raw, err := readAll(f, st.Size())
	if err != nil {
		return nil, 0, 0, "", err
	}
	o := fileOrientation(raw, mime)
	if o != 1 && mime == "image/webp" && int64(cfg.Width)*int64(cfg.Height) > theme.VariantMaxPixels {
		// The WebP encoder takes about 45 MiB a megapixel with alpha (measured): a turn re-encodes, so it
		// is capped like a variant.
		return nil, 0, 0, "", ErrTurnTooLarge
	}
	var m image.Image
	switch mime {
	case "image/jpeg":
		m, err = jpeg.Decode(bytes.NewReader(raw))
	case "image/png":
		m, err = png.Decode(bytes.NewReader(raw))
	case "image/webp":
		m, err = decodeWebP(bytes.NewReader(raw))
	}
	if err != nil {
		return nil, 0, 0, "", ErrUnsupported
	}

	if o != 1 {
		// Peak of a turn (25 MP): JPEG — 32 MB file + its decode (≤ 160 MB, maxJPEGDecode) + 100 MB RGBA turned
		// copy ≈ 292 MB while turning; the decode is garbage before the encode, which streams blocks into a
		// buffer of about the file's size. PNG — 32 MB file + 100 MB decode (maxDecodeBytes) + 100 MB turned copy
		// ≈ 232 MB; the encoder (zlib, a few MB of state) then holds the turned copy and its output only. Both stay
		// inside one decode plus one encode of the memory budget; WebP is capped above. Measured live peaks
		// (5000×5000, orientation 6, 2026-11-18): baseline JPEG 138 MB, PNG 192 MB.
		m = orient(m, o)
		if out, err = encodeAs(m, mime, raw); err != nil {
			return nil, 0, 0, "", fmt.Errorf("media: re-encode upright: %w", err)
		}
	} else if out, err = stripMetadata(raw, mime); err != nil {
		return nil, 0, 0, "", ErrUnsupported
	}
	b := m.Bounds()
	return out, b.Dx(), b.Dy(), dominantColor(m), nil
}

// encodeAs encodes m in the format of the original src, keeping src's colour profile where it can.
func encodeAs(m image.Image, mime string, src []byte) ([]byte, error) {
	var b bytes.Buffer
	switch mime {
	case "image/jpeg":
		if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 92}); err != nil {
			return nil, err
		}
		return withJPEGSegments(b.Bytes(), src), nil
	case "image/png":
		if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&b, m); err != nil {
			return nil, err
		}
		return withPNGColour(b.Bytes(), src), nil
	}
	lossless := false
	for _, c := range webpChunks(src) {
		lossless = lossless || c.typ == "VP8L"
	}
	if err := webp.Encode(&b, m, webp.Options{Quality: 92, Lossless: lossless, Method: webp.DefaultMethod}); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// processGIF checks a GIF upload: the pixel cap from its header, then its first frame decoded for the
// size and colour. The file itself is kept as it is.
func (s *Store) processGIF(ctx context.Context, f *os.File) (w, h int, colour string, err error) {
	cfg, err := checkConfig(ctx, f, "image/gif")
	if err != nil {
		return 0, 0, "", err
	}
	release, err := s.acquire(ctx)
	if err != nil {
		return 0, 0, "", err
	}
	defer release()
	m, err := gif.Decode(bufio.NewReader(io.NewSectionReader(f, 0, MaxSize)))
	if err != nil {
		return 0, 0, "", ErrUnsupported
	}
	return cfg.Width, cfg.Height, dominantColor(m), nil
}
