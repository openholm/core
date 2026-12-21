package site

import "testing"

func TestAdminURL(t *testing.T) {
	for _, c := range []struct{ host, want string }{
		{"admin.x", "https://admin.x/invite?token=t"},
		{"localhost", "http://localhost/invite?token=t"},
		{"localhost:8080", "http://localhost:8080/invite?token=t"},
		{"Site.LOCALHOST", "http://Site.LOCALHOST/invite?token=t"},
		{"notlocalhost.dev", "https://notlocalhost.dev/invite?token=t"},
	} {
		if got := AdminURL(c.host, "/invite?token=t"); got != c.want {
			t.Errorf("AdminURL(%q) = %q, want %q", c.host, got, c.want)
		}
	}
}

func TestOrigin(t *testing.T) {
	for _, c := range []struct{ host, devPort, want string }{
		{"example.com", "", "https://example.com"},
		{"example.com", "8080", "https://example.com"}, // the dev port is for dev hosts only
		{"site.localhost", "", "http://site.localhost"},
		{"site.localhost", "8080", "http://site.localhost:8080"},
	} {
		if got := Origin(c.host, c.devPort); got != c.want {
			t.Errorf("Origin(%q, %q) = %q, want %q", c.host, c.devPort, got, c.want)
		}
	}
}

func TestPublicURL(t *testing.T) {
	s := Site{DefaultLocale: "en", Host: "other.example", PrimaryHost: "example.com",
		Locales: []Locale{{Code: "en"}, {Code: "uk"}}}
	dev := Site{DefaultLocale: "en", PrimaryHost: "p.localhost", Locales: []Locale{{Code: "en"}, {Code: "uk"}}}
	for _, c := range []struct {
		s            Site
		locale, path string
		absolute     bool
		want         string
	}{
		{s, "en", "/", false, "/"},
		{s, "en", "/about", false, "/about"},
		{s, "", "/about", false, "/about"}, // no locale: the default
		{s, "uk", "/", false, "/uk/"},
		{s, "uk", "/about", false, "/uk/about"},
		{s, "en", "/about", true, "https://example.com/about"},
		{s, "uk", "/", true, "https://example.com/uk/"},
		{dev, "uk", "/about", true, "http://p.localhost/uk/about"},
		{dev, "en", "/", true, "http://p.localhost/"},
	} {
		if got := PublicURL(c.s, c.locale, c.path, c.absolute); got != c.want {
			t.Errorf("PublicURL(%q, %q, %v) = %q, want %q", c.locale, c.path, c.absolute, got, c.want)
		}
	}
}

func TestPublicURLPrefixed(t *testing.T) {
	s := Site{DefaultLocale: "en", PrimaryHost: "x.test", URLMode: URLPrefixed,
		Locales: []Locale{{Code: "en"}, {Code: "uk"}}}
	for _, c := range []struct {
		locale, path string
		absolute     bool
		want         string
	}{
		{"", "/", false, "/en/"},
		{"en", "/about", false, "/en/about"},
		{"uk", "/about", false, "/uk/about"},
		{"en", "/about", true, "https://x.test/en/about"},
	} {
		if got := PublicURL(s, c.locale, c.path, c.absolute); got != c.want {
			t.Errorf("PublicURL(%q, %q, %v) = %q, want %q", c.locale, c.path, c.absolute, got, c.want)
		}
	}
}
