package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"openholm.com/core/config"
	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/media/storage"
	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// mediaDriver is the storage of the configured driver: <DataDir>/media or the S3 bucket.
func mediaDriver(cfg config.Config) (storage.Driver, error) {
	if cfg.Storage == "s3" {
		return storage.NewS3(cfg.S3)
	}
	return storage.NewLocal(localMediaDir(cfg)), nil
}

// localMediaDir is where storage local keeps the originals.
func localMediaDir(cfg config.Config) string { return filepath.Join(cfg.DataDir, "media") }

// publicURL is the public address of the bucket's prefix ("https://media.site.test/openholm"), "" without a public URL.
func publicURL(c config.S3Config) string {
	p := strings.Trim(c.Prefix, "/")
	if c.PublicURL == "" || p == "" {
		return c.PublicURL
	}
	return c.PublicURL + "/" + (&url.URL{Path: p}).EscapedPath()
}

// publicBase is what browsers load media from: publicURL with storage s3. With storage local the setting is
// ignored, with a warning, so that a return to local needs one edit.
func publicBase(cfg config.Config) string {
	if cfg.Storage == "s3" {
		return publicURL(cfg.S3)
	}
	if cfg.S3.PublicURL != "" {
		slog.Warn("s3.public_url is ignored: storage is local")
	}
	return ""
}

// mediaPermissions are the core's media permissions; admin always has both.
var mediaPermissions = []module.Permission{
	{ID: media.PermUpload, Label: "Upload media", Group: "Media", Defaults: []string{"editor", "author", "site_owner"}},
	{ID: media.PermManage, Label: "Manage media files", Group: "Media", Defaults: []string{"editor", "site_owner"}},
}

// serveMedia answers /_media/{pid}/{name} on a site host.
func (a *App) serveMedia(w http.ResponseWriter, r *http.Request) {
	s, _ := site.FromContext(r.Context())
	name := chi.URLParam(r, "name")
	// chi matches on the escaped path when it has escapes Go would not make itself.
	if r.URL.RawPath != "" {
		var err error
		if name, err = url.PathUnescape(name); err != nil {
			http.NotFound(w, r)
			return
		}
	}
	a.media.ServeSite(w, r, s.ID, chi.URLParam(r, "pid"), name)
}

// serveVariant answers /_media/{pid}/v/{preset}/{file} on a site host with the presets of the site's theme, then
// with those of the other themes of its test.
func (a *App) serveVariant(w http.ResponseWriter, r *http.Request) {
	s, _ := site.FromContext(r.Context())
	sets := []map[string]theme.Preset{a.sitePresets(s.Theme)}
	for _, t := range a.themesOf(s) {
		if t.Manifest.ID != s.Theme {
			sets = append(sets, a.sitePresets(t.Manifest.ID))
		}
	}
	a.media.ServeVariantOf(w, r, s.ID, chi.URLParam(r, "pid"), chi.URLParam(r, "preset"), chi.URLParam(r, "file"), sets)
}

// themesOf are the themes whose files the site serves: s.Theme first, then the others of its test (s.Themes); only
// those in the build.
func (a *App) themesOf(s site.Site) []*theme.Theme {
	themes := a.themes()
	var out []*theme.Theme
	if t := themes[s.Theme]; t != nil {
		out = append(out, t)
	}
	for _, id := range s.Themes() {
		if t := themes[id]; t != nil && id != s.Theme {
			out = append(out, t)
		}
	}
	return out
}

// mergePresets puts together, once the themes are loaded, the presets of each theme's sites: the built-in ones,
// the modules' and the theme's. A theme preset named like a module's replaces it on that theme's sites, logged
// here, once, when the two differ.
func (a *App) mergePresets() {
	a.basePresets = theme.BuiltinPresets()
	maps.Copy(a.basePresets, a.presets)
	themes := a.themes()
	a.themePresets = make(map[string]map[string]theme.Preset, len(themes))
	for id, t := range themes {
		m := maps.Clone(a.basePresets)
		for name, p := range t.Presets {
			if by, ok := a.presetBy[name]; ok && a.presets[name] != p {
				slog.Warn("theme preset replaces a module preset", "theme", id, "preset", name, "module", by)
			}
			m[name] = p
		}
		a.themePresets[id] = m
	}
}

// sitePresets are the presets of the sites using theme themeID (one that is not installed: no theme's).
func (a *App) sitePresets(themeID string) map[string]theme.Preset {
	if m, ok := a.themePresets[themeID]; ok {
		return m
	}
	return a.basePresets
}

// presetsFor merges the presets of the themes ids (at least one), for what only needs the recipes: building ahead,
// uploading and purging. The first theme keeps its names; a name another theme gives another recipe is added as
// "<theme id>:<name>". The built-in names are the same in every theme and stay plain.
func (a *App) presetsFor(ids []string) map[string]theme.Preset {
	out := a.sitePresets(ids[0])
	if len(ids) == 1 {
		return out
	}
	out = maps.Clone(out)
	for _, id := range ids[1:] {
		for name, p := range a.themePresets[id] { // a theme that is not in the build has none
			if have, ok := out[name]; !ok {
				out[name] = p
			} else if have != p {
				out[id+":"+name] = p
			}
		}
	}
	return out
}

// buildPresets are the presets core.variants builds ahead for a file of the site: all of the site's but the icons,
// which only the site icon needs (they are built when first asked for).
func (a *App) buildPresets(ctx context.Context, siteID int64) map[string]theme.Preset {
	s, err := a.sites.ByID(ctx, siteID)
	if err != nil {
		slog.Warn("media: presets of a site", "site", siteID, "err", err)
		return nil
	}
	out := map[string]theme.Preset{}
	for name, p := range a.presetsFor(s.Themes()) {
		// A name of presetsFor may carry a theme id before a colon.
		if !strings.HasPrefix(name[strings.LastIndexByte(name, ':')+1:], "icon-") {
			out[name] = p
		}
	}
	return out
}

// subscribeVariants queues a file for its variants (core.variants) when it arrives, its bytes change or its focal
// point moves. Events come after the commit, so the run is queued on its own; in a CLI command the server's poll
// picks it up.
func (a *App) subscribeVariants() {
	for _, name := range []string{events.MediaUploaded, events.MediaReplaced, events.MediaUpdated} {
		a.events.Subscribe(name, 0, func(ctx context.Context, e events.Event) {
			if e.Media == "" {
				return
			}
			if err := a.enqueueVariants(ctx, e.SiteID, e.Media); err != nil {
				slog.Error("media: queue variants", "pid", e.Media, "err", err)
			}
		})
	}
	// A new theme brings its own presets: a scan builds their variants (one waiting scan at most).
	a.events.Subscribe(events.ThemeSwitched, 0, func(ctx context.Context, _ events.Event) { a.enqueueScan(ctx) })
}

// mediaImport runs "media import --host H --file PATH|- [--name N]": the file goes through the same
// checks as an upload in the admin, and its pid is printed. Bytes the site already has print the pid of
// that file (with a note on stderr), so seeding scripts can run twice.
func (a *App) mediaImport(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("media import", flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	host := flags.String("host", "", "site host")
	file := flags.String("file", "", "file path, or - for stdin")
	name := flags.String("name", "", "display name (default: the file's name; required with -)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *host == "" || *file == "" || flags.NArg() > 0 || (*file == "-" && *name == "") {
		return errors.New("media import: usage: --host H --file PATH|- [--name N] (--name is required with -)")
	}
	s, err := a.sites.ByHost(ctx, site.NormalizeHost(*host))
	if err != nil {
		return fmt.Errorf("media import: host %q: %w", *host, err)
	}
	var body io.Reader = a.stdin
	if *file != "-" {
		f, err := os.Open(*file)
		if err != nil {
			return fmt.Errorf("media import: %w", err)
		}
		defer f.Close()
		body = f
		if *name == "" {
			*name = filepath.Base(*file)
		}
	}
	it, err := a.media.Upload(ctx, media.UploadInput{SiteID: s.ID, Name: *name, Body: body})
	var dup *media.DuplicateError
	if errors.As(err, &dup) {
		fmt.Fprintf(a.stderr, "already in the library as %q\n", dup.Existing.Name)
		fmt.Fprintln(a.stdout, dup.Existing.PID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("media import: %w", err)
	}
	a.events.Publish(ctx, events.Event{Name: events.MediaUploaded, SiteID: s.ID, Media: it.PID})
	fmt.Fprintln(a.stdout, it.PID)
	return nil
}

// mediaTar runs "media tar [--since T]": a tar of the originals changed after T on stdout, for the backup
// pull. Those that cannot be read are left out and listed on stderr, with an error after the tar. It writes nothing, so it
// needs no migration.
func (a *App) mediaTar(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("media tar", flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	since := flags.String("since", "", "only files changed after this time (RFC3339; default: all)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("media tar: unexpected arguments %q", flags.Args())
	}
	var t time.Time
	if *since != "" {
		var err error
		if t, err = time.Parse(time.RFC3339, *since); err != nil {
			return fmt.Errorf("media tar: --since: %w", err)
		}
	}
	err := a.media.WriteTar(ctx, a.stdout, t)
	var skipped *media.SkippedError
	if errors.As(err, &skipped) {
		for _, f := range skipped.Files {
			fmt.Fprintf(a.stderr, "not in the tar: %s  %s: %s\n", f.PID, f.Key, f.Problem)
		}
	}
	return err
}

// mediaWriter is the core's module.MediaWriter.
type mediaWriter struct{ a *App }

func (w mediaWriter) Upload(ctx context.Context, siteID int64, name string, body io.Reader, by int64) (string, bool, error) {
	it, err := w.a.media.Upload(ctx, media.UploadInput{SiteID: siteID, Name: name, Body: body, By: by})
	return w.stored(ctx, it, err)
}

func (w mediaWriter) FromURL(ctx context.Context, siteID int64, rawURL string, by int64) (string, bool, error) {
	name, body, err := media.Fetch(ctx, w.a.fetchURL, rawURL)
	if err != nil {
		return "", false, err
	}
	defer body.Close()
	it, err := w.a.media.Upload(ctx, media.UploadInput{SiteID: siteID, Name: name, Body: body, By: by})
	// A read that broke off (the timeout, a reset, a body shorter than announced) is the fetch failing, whatever the
	// upload made of it.
	if err != nil && media.ReadErr(body) != nil && !errors.Is(err, media.ErrTooLarge) {
		return "", false, media.ErrURLFailed
	}
	if err == nil {
		// Fetch accepted the address, so it parses. The file is stored: a missing credit is not worth refusing it.
		src, _ := url.Parse(strings.TrimSpace(rawURL))
		if s, serr := w.a.sites.ByID(ctx, siteID); serr != nil {
			slog.ErrorContext(ctx, "media: credit of a file from a URL", "pid", it.PID, "err", serr)
		} else {
			locales := make([]string, len(s.Locales))
			for i, l := range s.Locales {
				locales[i] = l.Code
			}
			if cerr := w.a.media.SetCredit(ctx, it, locales, src.Hostname()); cerr != nil {
				slog.ErrorContext(ctx, "media: credit of a file from a URL", "pid", it.PID, "err", cerr)
			}
		}
	}
	return w.stored(ctx, it, err)
}

// stored is the answer of an upload that ended in err: bytes the site has are not an error, a new file is announced.
func (w mediaWriter) stored(ctx context.Context, it media.Item, err error) (string, bool, error) {
	var dup *media.DuplicateError
	switch {
	case errors.As(err, &dup):
		return dup.Existing.PID, true, nil
	case err != nil:
		return "", false, err
	}
	w.a.events.Publish(ctx, events.Event{Name: events.MediaUploaded, SiteID: it.SiteID, Media: it.PID})
	return it.PID, false, nil
}

func (w mediaWriter) Open(ctx context.Context, siteID int64, pid string) (io.ReadCloser, string, error) {
	it, err := w.a.media.Get(ctx, siteID, pid)
	if err != nil {
		return nil, "", err
	}
	if it.Trashed() {
		return nil, "", media.ErrNotFound
	}
	f, err := w.a.media.Open(ctx, it)
	if err != nil {
		return nil, "", fmt.Errorf("media: open %s: %w", pid, err)
	}
	return f, it.Name, nil
}
