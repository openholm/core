package media

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"syscall"
	"time"
)

// "From URL" limits: the whole fetch, and how many redirects are followed.
const (
	fetchTimeout   = 10 * time.Second
	fetchRedirects = 5
)

var (
	// ErrURLRefused is an address that is not https, or not on the public internet (also after a redirect).
	ErrURLRefused = errors.New("media: address refused")
	// ErrURLFailed is a fetch that did not give a file: network failure, an answer other than 200, a broken body.
	ErrURLFailed = errors.New("media: fetch failed")
)

// errAddrRefused is a connection to an address the fetch may not reach.
var errAddrRefused = errors.New("address not allowed")

// StatusError is a fetch answered with a status other than 200; errors.Is(err, ErrURLFailed) holds for it.
type StatusError struct{ Status int }

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s (HTTP %d)", ErrURLFailed.Error(), e.Status)
}
func (e *StatusError) Is(target error) bool { return target == ErrURLFailed }

// nonPublic are the ranges netip does not classify that are not plain public unicast: IPv4 shared address space
// (CGNAT), IETF protocol assignments, documentation (TEST-NET-1/2/3), benchmarking, reserved and "this network";
// IPv6 forms that carry an IPv4 address inside (IPv4-compatible, SIIT-translated, NAT64 well-known and
// local-use, 6to4, Teredo), discard-only, documentation and the deprecated site-local range. Refusing the carrying prefixes whole
// also covers every IPv4 address they could carry, private or not.
var nonPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("::ffff:0:0:0/96"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("fec0::/10"),
}

// PublicAddr reports whether a is a unicast address on the public internet: not loopback, private, link-local,
// multicast, unspecified, reserved, documentation or a translation/tunnel address (IPv4-mapped IPv6 addresses
// count as their IPv4 address).
func PublicAddr(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
		a.IsInterfaceLocalMulticast() || a.IsMulticast() || a.IsUnspecified() {
		return false
	}
	for _, p := range nonPublic {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// NewURLClient is the client of "From URL": https only, also after redirects; the address is checked after DNS,
// when each connection is made, so neither a name nor a redirect reaches an address allow refuses; no proxy;
// fetchTimeout for the whole fetch, body included. tlsConf nil is the system's roots.
func NewURLClient(allow func(netip.Addr) bool, tlsConf *tls.Config) *http.Client {
	dialer := &net.Dialer{
		Timeout: fetchTimeout,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return errAddrRefused
			}
			a, err := netip.ParseAddr(host)
			if err != nil || !allow(a) {
				return errAddrRefused
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: fetchTimeout,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         dialer.DialContext,
			TLSClientConfig:     tlsConf,
			TLSHandshakeTimeout: fetchTimeout,
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        4,
			IdleConnTimeout:     30 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= fetchRedirects {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" {
				return errAddrRefused
			}
			return nil
		},
	}
}

// readWatch keeps the first read error of r other than io.EOF.
type readWatch struct {
	r   io.Reader
	err error
}

func (w *readWatch) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	if err != nil && err != io.EOF && w.err == nil {
		w.err = err
	}
	return n, err
}

// fetchBody is the body of a fetched file; it remembers a read that broke off.
type fetchBody struct {
	readWatch
	c io.Closer
}

func (b *fetchBody) Close() error { return b.c.Close() }

// ReadErr is the first read error other than io.EOF that body, as Fetch returned it, gave: the fetch breaking
// off (the timeout, a reset, a body shorter than announced), which the upload that read it may report as another
// error. nil for a body that did not fail and for any body that Fetch did not return.
func ReadErr(body io.Reader) error {
	if b, ok := body.(*fetchBody); ok {
		return b.err
	}
	return nil
}

// FileNameOf is the last path segment of u, or its host when the path names no file.
func FileNameOf(u *url.URL) string {
	name := path.Base(u.Path)
	if name == "/" || name == "." || name == "" {
		return u.Hostname()
	}
	return name
}

// Fetch copies the file at the https address raw with c (NewURLClient's client): name is the last path segment of
// the final address, after redirects. The caller closes body and passes it to Upload, which stops it at MaxSize;
// ReadErr tells a body that broke off. An address that is not https, has no host or has a user, or a connection
// to an address c refuses (also after a redirect), is ErrURLRefused; any other failure is ErrURLFailed (a
// *StatusError for an answer other than 200); a file announced over MaxSize is ErrTooLarge.
func Fetch(ctx context.Context, c *http.Client, raw string) (name string, body io.ReadCloser, err error) {
	src, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || src.Scheme != "https" || src.Hostname() == "" || src.User != nil {
		return "", nil, ErrURLRefused
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.String(), nil)
	if err != nil {
		return "", nil, ErrURLRefused
	}
	req.Header.Set("User-Agent", "openholm")
	resp, err := c.Do(req)
	if err != nil {
		if errors.Is(err, errAddrRefused) {
			return "", nil, ErrURLRefused
		}
		return "", nil, ErrURLFailed
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return "", nil, &StatusError{Status: resp.StatusCode}
	}
	if resp.ContentLength > MaxSize {
		resp.Body.Close()
		return "", nil, ErrTooLarge
	}
	return FileNameOf(resp.Request.URL), &fetchBody{readWatch: readWatch{r: resp.Body}, c: resp.Body}, nil
}
