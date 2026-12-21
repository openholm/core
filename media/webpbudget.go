package media

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
)

// MaxHeavyWebPPixels caps a lossless, alpha or animated WebP. Its decode takes far more than the 4 bytes a pixel
// checkConfig budgets (libwebp's work buffers and alpha plane, the YUVA copy, the NRGBA result): measured
// 2026-11-20, 25 MP with alpha peaked at ~380 MiB of live heap, 12 MP at ~200 MiB, past or at the memory budget
// on its own. A lossy opaque WebP keeps the 25 MP cap (~195 MiB).
const MaxHeavyWebPPixels = 12_000_000

// VP8X flags (WebP container spec): the file has an alpha channel, or is an animation.
const (
	vp8xAlpha = 0x10
	vp8xAnim  = 0x02
)

// webpHeavy reports whether the WebP in r is lossless, has alpha or is animated, from its chunk headers only: a
// VP8L, ALPH, ANIM or ANMF chunk, or the VP8X alpha or animation flag. The chunk data is skipped (sought past when
// r can seek). A file it cannot walk counts as heavy.
func webpHeavy(r io.Reader) bool {
	var h [12]byte
	if _, err := io.ReadFull(r, h[:]); err != nil || string(h[:4]) != "RIFF" || string(h[8:]) != "WEBP" {
		return true
	}
	left := int64(binary.LittleEndian.Uint32(h[4:])) - 4 // libwebp reads no further than the RIFF size
	for left >= 8 {
		var c [8]byte
		if _, err := io.ReadFull(r, c[:]); err != nil {
			return true
		}
		n := int64(binary.LittleEndian.Uint32(c[4:]))
		n += n & 1
		switch string(c[:4]) {
		case "VP8L", "ALPH", "ANIM", "ANMF":
			return true
		case "VP8X":
			var f [1]byte
			if n < 1 {
				return true
			}
			if _, err := io.ReadFull(r, f[:]); err != nil || f[0]&(vp8xAlpha|vp8xAnim) != 0 {
				return true
			}
			n--
			left--
		}
		if err := skip(r, n); err != nil {
			return true
		}
		left -= 8 + n
	}
	return false
}

// skip moves r n bytes on.
func skip(r io.Reader, n int64) error {
	if sk, ok := r.(io.Seeker); ok {
		_, err := sk.Seek(n, io.SeekCurrent)
		return err
	}
	_, err := io.CopyN(io.Discard, r, n)
	if err == io.EOF {
		return nil // a short last chunk: the decoder judges it
	}
	return err
}

// refuseHeavyWebP refuses to decode src when it is a lossless, alpha or animated WebP over MaxHeavyWebPPixels:
// a file stored before uploads refused it would not fit the memory budget (it is never decoded, only skipped).
func refuseHeavyWebP(ctx context.Context, src Source) error {
	if src.MIME != "image/webp" || int64(src.Width)*int64(src.Height) <= MaxHeavyWebPPixels {
		return nil
	}
	rc, err := src.Open(ctx)
	if err != nil {
		return fmt.Errorf("media: open original: %w", err)
	}
	defer rc.Close()
	body := &sourceReader{rc: rc}
	var r io.Reader = body
	if sk, ok := rc.(io.Seeker); ok {
		r = struct {
			io.Reader
			io.Seeker
		}{body, sk}
	}
	heavy := webpHeavy(r)
	if body.err != nil {
		return fmt.Errorf("media: read original: %w", body.err)
	}
	if heavy {
		return imageError{fmt.Errorf("media: a lossless, alpha or animated WebP over %d pixels is not decoded: %w", MaxHeavyWebPPixels, ErrTooManyPixels)}
	}
	return nil
}
