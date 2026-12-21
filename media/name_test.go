package media

import (
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

func TestSafeName(t *testing.T) {
	long := strings.Repeat("ж", 200) + ".png"
	for in, want := range map[string]string{
		"Знімок екрана 2026-11-17 о 12.14.png": "Знімок-екрана-2026-11-17-о-12.14.png",
		"../../x.png":                   "x.png",
		`a"b.png`:                       "ab.png",
		`C:\Users\me\photo.JPG`:         "photo.JPG",
		"a   b\tc.png":                  "a-b-c.png",
		"<script>alert(1)</script>.svg": "script.svg",
		"report%2F..%2Fx.pdf":           "report2F..2Fx.pdf",
		"?#&=.png":                      "file.png",
		".env":                          "file.env",
		"..":                            "file",
		"":                              "file",
		"   ":                           "file",
		"///":                           "file",
		"-rf .pdf":                      "rf.pdf",
		"version 1.0 final":             "version-1.0-final",
	} {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
		}
	}
	// A decomposed name (as macOS writes it) comes out composed: "й" stays one letter.
	if got := SafeName(norm.NFD.String("йжак.png")); got != "йжак.png" {
		t.Errorf("SafeName(NFD) = %q, want %q", got, "йжак.png")
	}
	got := SafeName(long)
	if n := utf8.RuneCountInString(got); n != 120 || !strings.HasSuffix(got, ".png") {
		t.Errorf("SafeName(long) = %d runes %q, want 120 ending .png", n, got)
	}
}

func TestContentDisposition(t *testing.T) {
	for name, want := range map[string]string{
		"Знімок екрана.png": "inline; filename*=UTF-8''%D0%97%D0%BD%D1%96%D0%BC%D0%BE%D0%BA%20%D0%B5%D0%BA%D1%80%D0%B0%D0%BD%D0%B0.png",
		`a"b.png`:           "inline; filename*=UTF-8''a%22b.png",
		"../../x.png":       "inline; filename*=UTF-8''..%2F..%2Fx.png",
		"a;b\r\nc.png":      "inline; filename*=UTF-8''a%3Bb%0D%0Ac.png",
		"":                  "inline; filename*=UTF-8''file",
	} {
		if got := ContentDisposition("inline", name); got != want {
			t.Errorf("ContentDisposition(%q) = %q, want %q", name, got, want)
		}
	}
}
