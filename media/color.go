package media

import (
	"fmt"
	"image"

	"golang.org/x/image/draw"
)

// dominantColor is the average colour of a 16×16 CatmullRom thumbnail of m as "#rrggbb", weighted by
// alpha; "" when m is fully transparent. It is the placeholder colour shown while the image loads.
func dominantColor(m image.Image) string {
	thumb := image.NewRGBA(image.Rect(0, 0, 16, 16))
	draw.CatmullRom.Scale(thumb, thumb.Bounds(), m, m.Bounds(), draw.Src, nil)
	var r, g, b, a uint64
	for i := 0; i < len(thumb.Pix); i += 4 {
		// RGBA is alpha-premultiplied: the sums are already weighted.
		r += uint64(thumb.Pix[i])
		g += uint64(thumb.Pix[i+1])
		b += uint64(thumb.Pix[i+2])
		a += uint64(thumb.Pix[i+3])
	}
	if a == 0 {
		return ""
	}
	avg := func(c uint64) uint64 { return min(255, (c*255+a/2)/a) }
	return fmt.Sprintf("#%02x%02x%02x", avg(r), avg(g), avg(b))
}
