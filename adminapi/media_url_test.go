package adminapi

import (
	"context"
	"image/color"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"

	"openholm.com/core/media"
)

func fromURL(e *env, siteID int64, url string, opts ...reqOpt) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do("POST", "/sites/"+strconv.FormatInt(siteID, 10)+"/media/from-url", map[string]string{"url": url}, opts...)
}

// Only https, and never an address that is not on the public internet, checked when the connection is made (after
// DNS), so a name resolving to a private address is refused too.
func TestFromURLRefusesPrivateIP(t *testing.T) {
	e := newEnvWith(t, "admin.example", mediaPerms, nil)
	a := e.site("a.example")
	e.user("owner@example.com", true)
	c := withCookie(e.signIn("owner@example.com", goodPw))

	for _, u := range []string{
		"http://127.0.0.1",
		"https://10.0.0.1/x.png",
		"https://127.0.0.1/x.png",
		"https://[::1]/x.png",
		"https://169.254.169.254/latest/meta-data",
		"https://localhost/x.png",
		"https://0.0.0.0/x.png",
		"ftp://example.com/x.png",
		"not a url",
	} {
		p := wantProblem(t, fromURL(e, a.ID, u, c), http.StatusUnprocessableEntity, "url_refused")
		wantLocation(t, p, "/url")
	}
	if n := countMedia(t, e); n != 0 {
		t.Errorf("refused addresses stored %d files", n)
	}
}

func TestPublicAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.216.34": true, "2606:2800:220:1::1": true,
		"127.0.0.1": false, "10.1.2.3": false, "172.16.0.1": false, "192.168.1.1": false, "169.254.1.1": false,
		"100.64.0.1": false, "0.0.0.0": false, "224.0.0.1": false, "255.255.255.255": false, "::1": false,
		"fe80::1": false, "fc00::1": false, "ff02::1": false, "::": false, "::ffff:127.0.0.1": false, "::ffff:10.0.0.1": false,
		// Documentation, and IPv6 that carries IPv4 (NAT64, 6to4, Teredo), whatever it carries.
		"192.0.2.1": false, "198.51.100.7": false, "203.0.113.9": false,
		"64:ff9b::a00:1": false, "64:ff9b::5db8:d822": false, "64:ff9b:1::1": false,
		"2002:a00:1::1": false, "2002:5db8:d822::1": false, "2001:0:4136:e378::1": false,
		"100::1": false, "2001:db8::1": false, "fec0::1": false,
		// IPv4-compatible (::/96) and SIIT (::ffff:0:0:0/96), private and public inside.
		"::a00:1": false, "::5db8:d822": false, "::ffff:0:a00:1": false, "::ffff:0:5db8:d822": false,
		"2001:4860:4860::8888": true, "8.8.8.8": true,
	} {
		if got := media.PublicAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("media.PublicAddr(%s) = %v, want %v", addr, got, want)
		}
	}
}

// A public file is copied into the library under its name, the credit filled with its host; a redirect is
// followed only to another allowed https address.
func TestFromURLCopies(t *testing.T) {
	png := pngBytes(t, 8, 6, color.NRGBA{0x20, 0x40, 0x60, 0xff})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/img/jetstream-overview.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(png)
		case "/to-private":
			http.Redirect(w, r, "https://10.0.0.1/x.png", http.StatusFound)
		case "/to-http":
			http.Redirect(w, r, "http://"+r.Host+"/img/jetstream-overview.png", http.StatusFound)
		case "/short":
			// Announces more than it sends: the read breaks off.
			w.Header().Set("Content-Length", "100000")
			w.Write(png[:len(png)/2])
		case "/big":
			w.Write(make([]byte, 33<<20))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	// The test server is on loopback: this client allows loopback and trusts the server's certificate, and
	// still refuses private addresses.
	allow := func(a netip.Addr) bool { return a.IsLoopback() || media.PublicAddr(a) }
	e := newEnvWith(t, "admin.example", mediaPerms, func(d *Deps) {
		d.FetchURL = media.NewURLClient(allow, srv.Client().Transport.(*http.Transport).TLSClientConfig)
	})
	a := e.site("a.example")
	if err := e.sites.AddLocale(context.Background(), a.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	e.user("owner@example.com", true)
	c := withCookie(e.signIn("owner@example.com", goodPw))
	host := strings.TrimPrefix(srv.URL, "https://")

	rec := fromURL(e, a.ID, srv.URL+"/img/jetstream-overview.png", c)
	var it MediaItem
	decode(t, rec, &it)
	if rec.Code != http.StatusCreated || it.Name != "jetstream-overview.png" || it.Width != 8 || it.Kind != "image" {
		t.Fatalf("copy = %d %s", rec.Code, rec.Body)
	}
	hostname := strings.Split(host, ":")[0]
	if it.Text["en"].Credit != hostname || it.Text["uk"].Credit != hostname {
		t.Errorf("credit = %+v, want %s in every language", it.Text, hostname)
	}
	// The same file again is the usual duplicate answer.
	wantProblem(t, fromURL(e, a.ID, srv.URL+"/img/jetstream-overview.png", c), http.StatusConflict, "duplicate")

	wantProblem(t, fromURL(e, a.ID, srv.URL+"/to-private", c), http.StatusUnprocessableEntity, "url_refused")
	wantProblem(t, fromURL(e, a.ID, srv.URL+"/to-http", c), http.StatusUnprocessableEntity, "url_refused")
	wantProblem(t, fromURL(e, a.ID, srv.URL+"/missing.png", c), http.StatusUnprocessableEntity, "url_failed")
	wantProblem(t, fromURL(e, a.ID, srv.URL+"/short", c), http.StatusUnprocessableEntity, "url_failed")
	wantProblem(t, fromURL(e, a.ID, srv.URL+"/big", c), http.StatusRequestEntityTooLarge, "too_large")
	if n := countMedia(t, e); n != 1 {
		t.Errorf("files = %d, want 1", n)
	}
}

func TestFromURLNeedsUpload(t *testing.T) {
	e := newEnvWith(t, "admin.example", mediaPerms, nil)
	a := e.site("a.example")
	viewer := e.user("viewer@example.com", false)
	e.setRole(viewer, a, e.roleWith("Viewer"))
	wantProblem(t, fromURL(e, a.ID, "https://example.com/x.png", withCookie(e.signIn("viewer@example.com", goodPw))), http.StatusForbidden, "forbidden")
}
