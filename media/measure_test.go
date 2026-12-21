//go:build measure

// Memory measure for the WebP pipeline. Not part of the normal test run: build the binary with
//
//	go test -c -tags=measure,nodynamic -o openholm-measure ./media
//
// and run each case in its own process (VmHWM is per process), under the limits of the real container
// (compose.yaml: mem_limit 512m, GOMEMLIMIT=400MiB). <dir> holds openholm-measure and the fixtures:
//
//	docker run --rm -m 512m -e GOMEMLIMIT=400MiB -v <dir>:/m alpine:3.20 /m/openholm-measure -test.run 'TestMeasure/<case>' -test.v
//	docker run --rm -m 512m -e GOMEMLIMIT=400MiB -e OPENHOLM_MEASURE_DIR=/m -v <dir>:/m alpine:3.20 /m/openholm-measure -test.run 'TestMeasure/<case>' -test.v
//
// The first form is for the encode cases, the second for every decode case. Cases:
//
//	encode-3mp-alpha      1732x1732 with alpha, the variant encode (3 MP, VariantMaxPixels, is the production maximum)
//	encode-2000-alpha     2000x2000 with alpha (4 MP): what-if only, the old cap (410 MiB VmHWM on the VPS)
//	encode-2400-alpha     2400x2400 with alpha (5.76 MP): what-if only, an upper reference
//	decode-12mp-lossless  4000x3000 lossless: the largest heavy WebP production decodes (MaxHeavyWebPPixels)
//	decode-12mp-alpha     4000x3000 lossy with alpha: the same, with alpha
//	decode-25mp-lossy     5000x5000 lossy opaque: the largest lossy WebP production decodes (MaxPixels)
//	decode-25mp-lossless  5000x5000 lossless: what-if only, production refuses it (over MaxHeavyWebPPixels)
//	decode-25mp-alpha     5000x5000 lossy with alpha: what-if only, refused likewise
//
// Each case builds its input, resets the peak (VmHWM) and runs the real path of the variant pipeline. The decode
// inputs are WebP files: with OPENHOLM_MEASURE_DIR set they are read from <case>.webp there, and a missing or unreadable
// file fails the case. Building a 25 MP WebP takes more memory than the 512m limit, so make the files once with
// OPENHOLM_MEASURE_MAKE=1 (they are built and written to OPENHOLM_MEASURE_DIR) in a container with more memory, e.g. -m 6g and
// no GOMEMLIMIT. Without OPENHOLM_MEASURE_DIR a decode case builds its input in memory.
package media

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/gen2brain/webp"

	"openholm.com/core/theme"
)

// sceneRGBA is a photo-like test image: a smooth gradient with grain, and, with alpha, a soft transparent edge.
func sceneRGBA(w, h int, alpha bool) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	seed := uint32(2463534242)
	for y := 0; y < h; y++ {
		row := m.Pix[y*m.Stride:]
		for x := 0; x < w; x++ {
			seed ^= seed << 13
			seed ^= seed >> 17
			seed ^= seed << 5
			n := int(seed & 15)
			a := 255
			if alpha {
				a = 40 + (x*215)/w // 40…255 across the width
			}
			p := row[x*4 : x*4+4]
			r, g, b := (x*255/w+n)&255, (y*255/h+n)&255, ((x+y)*255/(w+h)+n)&255
			p[0], p[1], p[2], p[3] = uint8(r*a/255), uint8(g*a/255), uint8(b*a/255), uint8(a) // premultiplied
		}
	}
	return m
}

// procStatus returns a field of /proc/self/status in KiB (0 when absent).
func procStatus(t *testing.T, field string) int {
	t.Helper()
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, field+":"); ok {
			var kb int
			fmt.Sscanf(strings.TrimSpace(v), "%d", &kb)
			return kb
		}
	}
	return 0
}

// resetPeak drops what the build left behind and sets VmHWM to the current RSS (Linux 4.0+); false when it can't.
func resetPeak() bool {
	runtime.GC()
	debug.FreeOSMemory()
	return os.WriteFile("/proc/self/clear_refs", []byte("5"), 0) == nil
}

// measure runs fn after a peak reset and prints the peaks.
func measure(t *testing.T, name string, fn func()) {
	t.Helper()
	reset := resetPeak()
	rss, hwm := procStatus(t, "VmRSS"), procStatus(t, "VmHWM")
	fn()
	after := procStatus(t, "VmHWM")
	t.Logf("MEASURE %s: peak reset=%v, before RSS=%d MiB HWM=%d MiB, after VmHWM=%d MiB (%d KiB)",
		name, reset, rss>>10, hwm>>10, after>>10, after)
	if !reset {
		t.Logf("MEASURE %s: VmHWM includes the build of the input (peak could not be reset)", name)
	}
}

// measureEncode is the variant encode of a w×h image with alpha: the pixels are the RGBA a render makes, the
// encode is Store.encodeVariant, as in the worker (method 4) and on demand (method 2).
func measureEncode(t *testing.T, w, h, method int) {
	px := sceneRGBA(w, h, true)
	p, err := theme.ParsePreset("fit 100x webp q80")
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{}
	measure(t, fmt.Sprintf("encode %dx%d alpha method %d", w, h, method), func() {
		out, err := s.encodeVariant(px, p, method)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("encoded %d bytes", len(out))
	})
}

// measureDecode is the decode of a w×h WebP as processImage and decodeSource do it: the file in memory, then
// decodeWebP. lossless picks a lossless file, otherwise a lossy one, with alpha when alpha is set.
func measureDecode(t *testing.T, name string, w, h int, lossless, alpha bool) {
	var raw []byte
	dir, makeIn := os.Getenv("OPENHOLM_MEASURE_DIR"), os.Getenv("OPENHOLM_MEASURE_MAKE") != ""
	file := filepath.Join(dir, name+".webp")
	if dir != "" && !makeIn {
		var err error
		if raw, err = os.ReadFile(file); err != nil {
			t.Fatalf("OPENHOLM_MEASURE_DIR is set but the input is not readable (make it with OPENHOLM_MEASURE_MAKE=1): %v", err)
		}
	}
	if raw == nil {
		var b bytes.Buffer
		m := sceneRGBA(w, h, alpha)
		// Straight alpha for the encoder, like the pipeline's toNRGBA.
		if err := webp.Encode(&b, toNRGBA(m), webp.Options{Quality: 80, Lossless: lossless}); err != nil {
			t.Fatal(err)
		}
		raw = b.Bytes()
		if dir != "" {
			if err := os.WriteFile(file, raw, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("input %s: %d bytes", name, len(raw))
	if dir != "" && makeIn {
		return // inputs only
	}
	measure(t, name, func() {
		m, err := decodeWebP(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if b := m.Bounds(); b.Dx() != w || b.Dy() != h {
			t.Fatalf("decoded %v", b)
		}
		runtime.KeepAlive(m)
	})
	runtime.KeepAlive(raw)
}

func TestMeasure(t *testing.T) {
	t.Run("encode-3mp-alpha", func(t *testing.T) { measureEncode(t, 1732, 1732, MethodBackground) })
	t.Run("encode-2000-alpha", func(t *testing.T) { measureEncode(t, 2000, 2000, MethodBackground) })
	t.Run("encode-2400-alpha", func(t *testing.T) { measureEncode(t, 2400, 2400, MethodBackground) })
	t.Run("decode-12mp-lossless", func(t *testing.T) { measureDecode(t, "decode-12mp-lossless", 4000, 3000, true, false) })
	t.Run("decode-12mp-alpha", func(t *testing.T) { measureDecode(t, "decode-12mp-alpha", 4000, 3000, false, true) })
	t.Run("decode-25mp-lossy", func(t *testing.T) { measureDecode(t, "decode-25mp-lossy", 5000, 5000, false, false) })
	t.Run("decode-25mp-lossless", func(t *testing.T) { measureDecode(t, "decode-25mp-lossless", 5000, 5000, true, false) })
	t.Run("decode-25mp-alpha", func(t *testing.T) { measureDecode(t, "decode-25mp-alpha", 5000, 5000, false, true) })
}
