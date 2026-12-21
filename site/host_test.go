package site

import (
	"errors"
	"testing"
)

// CleanHost's answer is clean: cleaning it again changes nothing, and it is what the store would keep.
func TestCleanHostIdempotent(t *testing.T) {
	for _, in := range []string{
		"WWW.Site.test.", "  site.test  ", "blog.site.test:443", "Shop.Site.Test.:80", " Api.Site.test.:443 ",
		"localhost", "a-b.example", "x.dev.",
	} {
		h, err := CleanHost(in)
		if err != nil {
			t.Errorf("CleanHost(%q): %v", in, err)
			continue
		}
		if again, err := CleanHost(h); err != nil || again != h {
			t.Errorf("CleanHost(CleanHost(%q)) = %q, %v; want %q", in, again, err, h)
		}
		if n := NormalizeHost(h); n != h {
			t.Errorf("NormalizeHost(CleanHost(%q)) = %q, want %q", in, n, h)
		}
	}
	for _, in := range []string{"admin.localhost..", "x.site.test . ", "a..b", " .x.dev", "x.dev:8080", "x.dev :443", ".", ""} {
		if h, err := CleanHost(in); !errors.Is(err, ErrInvalidHost) {
			t.Errorf("CleanHost(%q) = %q, %v; want ErrInvalidHost", in, h, err)
		}
	}
}
