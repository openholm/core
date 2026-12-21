package media

import (
	"image"
	"io"

	"github.com/gen2brain/webp"
)

// WebP input: gen2brain/webp hands back libwebp's YUV planes, which are limited range
// (BT.601 studio swing, Y 16…235). image.YCbCr reads them as full range (JFIF) and lifts dark colours:
// (16,17,19) comes out as (29,32,29). They are converted here with the limited-range formula instead,
// in integers scaled by 1024:
//
//	y' = 1.164·(Y−16)
//	R = y' + 1.596·(Cr−128)
//	G = y' − 0.813·(Cr−128) − 0.391·(Cb−128)
//	B = y' + 2.018·(Cb−128)

// decodeWebP decodes a WebP image to NRGBA with correct colours. An animated WebP comes back as its first
// frame, already RGB.
func decodeWebP(r io.Reader) (image.Image, error) {
	m, err := webp.Decode(r)
	if err != nil {
		return nil, err
	}
	switch m := m.(type) {
	case *image.NYCbCrA:
		return limitedToNRGBA(&m.YCbCr, m.A, m.AStride), nil
	case *image.YCbCr:
		return limitedToNRGBA(m, nil, 0), nil
	}
	return m, nil
}

// limitedToNRGBA converts limited-range YCbCr planes, with an optional alpha plane, to NRGBA.
func limitedToNRGBA(m *image.YCbCr, alpha []byte, aStride int) *image.NRGBA {
	b := m.Rect
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := dst.Pix[(y-b.Min.Y)*dst.Stride:]
		for x := b.Min.X; x < b.Max.X; x++ {
			yi, ci := m.YOffset(x, y), m.COffset(x, y)
			p := row[(x-b.Min.X)*4 : (x-b.Min.X)*4+4]
			p[0], p[1], p[2] = limitedToRGB(m.Y[yi], m.Cb[ci], m.Cr[ci])
			p[3] = 0xff
			if alpha != nil {
				p[3] = alpha[(y-b.Min.Y)*aStride+(x-b.Min.X)]
			}
		}
	}
	return dst
}

// limitedToRGB converts one limited-range BT.601 YCbCr colour to RGB, clamped to 0…255.
func limitedToRGB(y, cb, cr uint8) (r, g, b uint8) {
	yy := 1192 * (int32(y) - 16)
	cbb, crr := int32(cb)-128, int32(cr)-128
	return clamp8((yy + 1634*crr + 512) >> 10), clamp8((yy - 833*crr - 400*cbb + 512) >> 10), clamp8((yy + 2066*cbb + 512) >> 10)
}

func clamp8(v int32) uint8 {
	switch {
	case v < 0:
		return 0
	case v > 255:
		return 255
	}
	return uint8(v)
}
