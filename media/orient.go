package media

import (
	"image"
	"image/color"
)

// orient returns m turned upright for an EXIF orientation 2…8 (1 and anything else: m itself). A JPEG's
// YCbCr becomes RGBA; other images keep their pixels as NRGBA.
func orient(m image.Image, o int) image.Image {
	if o < 2 || o > 8 {
		return m
	}
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if o >= 5 { // 5…8 swap the axes
		dw, dh = h, w
	}
	// src maps a destination pixel to its source pixel, both relative to their origin.
	src := func(x, y int) (int, int) {
		switch o {
		case 2:
			return w - 1 - x, y
		case 3:
			return w - 1 - x, h - 1 - y
		case 4:
			return x, h - 1 - y
		case 5:
			return y, x
		case 6:
			return y, h - 1 - x
		case 7:
			return w - 1 - y, h - 1 - x
		}
		return w - 1 - y, x // 8
	}
	switch m := m.(type) {
	case *image.YCbCr:
		dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
		for y := range dh {
			for x := range dw {
				sx, sy := src(x, y)
				sx, sy = sx+b.Min.X, sy+b.Min.Y
				yi, ci := m.YOffset(sx, sy), m.COffset(sx, sy)
				r, g, bl := color.YCbCrToRGB(m.Y[yi], m.Cb[ci], m.Cr[ci])
				p := dst.Pix[y*dst.Stride+x*4:]
				p[0], p[1], p[2], p[3] = r, g, bl, 0xff
			}
		}
		return dst
	case *image.NRGBA:
		dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
		copyPixels(dst.Pix, dst.Stride, m.Pix, func(x, y int) int { return m.PixOffset(x+b.Min.X, y+b.Min.Y) }, dw, dh, src)
		return dst
	case *image.RGBA:
		dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
		copyPixels(dst.Pix, dst.Stride, m.Pix, func(x, y int) int { return m.PixOffset(x+b.Min.X, y+b.Min.Y) }, dw, dh, src)
		return dst
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		for x := range dw {
			sx, sy := src(x, y)
			dst.Set(x, y, m.At(sx+b.Min.X, sy+b.Min.Y))
		}
	}
	return dst
}

// copyPixels fills a 4-byte-per-pixel destination at origin (0, 0) from a source of the same layout:
// src maps each destination pixel to a source pixel, at locates that one in pix.
func copyPixels(dst []byte, dstStride int, pix []byte, at func(x, y int) int, dw, dh int, src func(x, y int) (int, int)) {
	for y := range dh {
		for x := range dw {
			i := at(src(x, y))
			copy(dst[y*dstStride+x*4:y*dstStride+x*4+4], pix[i:i+4])
		}
	}
}
