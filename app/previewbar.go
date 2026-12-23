package app

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"log/slog"
	"strings"
	"time"

	"openholm.com/core/auth"
	"openholm.com/core/preview"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// coreStrings are the core's own public strings (strings/<locale>.json), merged into publicStrings before modules
// register theirs. Module keys start with the module name, so "preview." never clashes.
//
//go:embed strings/*.json
var coreStrings embed.FS

// seedCoreStrings merges coreStrings into a.publicStrings.
func (a *App) seedCoreStrings() error {
	files, err := fs.Glob(coreStrings, "strings/*.json")
	if err != nil {
		return err
	}
	for _, name := range files {
		raw, err := coreStrings.ReadFile(name)
		if err != nil {
			return err
		}
		msgs, err := theme.ParseMessages(raw)
		if err != nil {
			return fmt.Errorf("core strings %s: %w", name, err)
		}
		locale := strings.TrimSuffix(strings.TrimPrefix(name, "strings/"), ".json")
		if a.publicStrings[locale] == nil {
			a.publicStrings[locale] = map[string]theme.Message{}
		}
		for k, v := range msgs {
			a.publicStrings[locale][k] = v
			if a.coreKeys == nil {
				a.coreKeys = map[string]bool{}
			}
			a.coreKeys[k] = true
		}
	}
	return nil
}

// guestBarKey holds the *guestBar of a share-link preview; panel previews and public pages have none.
type guestBarKey struct{}

// guestBar is what the bar on a share link shows. Name and Email are empty when the contact is hidden.
type guestBar struct {
	ExpiresAt   time.Time
	Name, Email string
}

// guestBar builds the bar of a share token. The author's contact is shown only when the link allows it and the
// account still exists and is not disabled; a failed lookup hides it and never fails the page.
func (a *App) guestBar(ctx context.Context, tok preview.Token) *guestBar {
	gb := &guestBar{ExpiresAt: tok.ExpiresAt}
	if !tok.ShowContact || tok.CreatedBy == nil || a.auth == nil {
		return gb
	}
	u, err := a.auth.UserByID(ctx, *tok.CreatedBy)
	switch {
	case errors.Is(err, auth.ErrNotFound):
	case err != nil:
		slog.ErrorContext(ctx, "preview: load link author", "user", *tok.CreatedBy, "err", err)
	case u.DisabledAt == nil:
		gb.Name, gb.Email = u.Name, u.Email
	}
	return gb
}

// previewBarView is the data of a theme's "preview-bar" template. ExpiresAt is formatted in the site time zone;
// Name and Email are empty when the contact is hidden.
type previewBarView struct {
	Locale, ExpiresAt, Name, Email string
	ExpiresAtTime                  time.Time // UTC

	theme         *theme.Theme
	over, extra   theme.Strings // the site's overrides; the core's and modules' strings
	defaultLocale string
}

// T is the theme's string for key in the entry's language, else the core's or a module's; a key missing in both
// the entry's and the site's default language falls back to en.
func (v previewBarView) T(key string, count ...int) string {
	s := v.theme.TLookup(v.over, v.extra, v.Locale, v.defaultLocale, key, count...)
	if s == key {
		s = v.theme.TLookup(v.over, v.extra, "en", "en", key, count...)
	}
	return s
}

// barStyle is the core bar's default look. Every rule sits under :where(), so any rule of the theme wins.
const barStyle = `:where(.openholm-preview-bar){position:static;margin:0;padding:8px 16px;background:#fff6d5;color:#3b3000;` +
	`border-bottom:1px solid #e3cf7d;font:14px/1.45 system-ui,-apple-system,sans-serif;text-align:center}` +
	`:where(.openholm-preview-bar p){margin:0}:where(.openholm-preview-bar a){color:inherit;text-decoration:underline}`

// guestBarHTML is the bar of a share-link preview: the theme's "preview-bar" template when it has one and it
// runs, else the core bar. nil when ctx holds no guest bar.
func (rd renderer) guestBarHTML(ctx context.Context, h *viewHelpers, t *theme.Theme) []byte {
	gb, _ := ctx.Value(guestBarKey{}).(*guestBar)
	if gb == nil {
		return nil
	}
	zone, _ := h.Setting("general.timeZone").(string)
	s, _ := site.FromContext(ctx)
	v := previewBarView{Locale: site.LocaleFrom(ctx), ExpiresAt: gb.ExpiresAt.In(theme.Location(zone)).Format("2006-01-02 15:04"),
		ExpiresAtTime: gb.ExpiresAt.UTC(), Name: gb.Name, Email: gb.Email,
		theme: t, over: rd.app.overrides(ctx, s.ID), extra: rd.app.publicStrings, defaultLocale: s.DefaultLocale}
	if t != nil && t.Has("preview-bar") {
		var buf bytes.Buffer
		if err := t.Execute(&buf, "preview-bar", v); err == nil {
			return buf.Bytes()
		} else {
			slog.ErrorContext(ctx, "render failed", "theme", s.Theme, "template", "preview-bar", "err", err)
		}
	}
	return coreBar(v)
}

// coreBar is the core's bar. The strings are escaped first, then the placeholders take escaped values.
func coreBar(v previewBarView) []byte {
	var b strings.Builder
	b.WriteString(`<div class="openholm-preview-bar" role="note"><style>` + barStyle + `</style><p class="openholm-preview-bar__text">`)
	b.WriteString(strings.ReplaceAll(html.EscapeString(v.T("preview.bar.draft")), "{expiresAt}", html.EscapeString(v.ExpiresAt)))
	b.WriteString(`</p>`)
	var parts []string
	if v.Name != "" {
		parts = append(parts, html.EscapeString(v.Name))
	}
	if v.Email != "" {
		e := html.EscapeString(v.Email)
		parts = append(parts, `<a href="mailto:`+e+`">`+e+`</a>`)
	}
	if len(parts) > 0 {
		b.WriteString(`<p class="openholm-preview-bar__contact">`)
		b.WriteString(strings.ReplaceAll(html.EscapeString(v.T("preview.bar.contact")), "{contact}", strings.Join(parts, ", ")))
		b.WriteString(`</p>`)
	}
	b.WriteString(`</div>`)
	return []byte(b.String())
}

// bodyStart is the index just after the first <body> start tag (any case, attributes allowed); with none, just
// after </head>; with neither, 0.
func bodyStart(page []byte) int {
	for from := 0; ; {
		i := indexFold(page, "<body", from)
		if i < 0 {
			break
		}
		if j := i + len("<body"); j == len(page) || page[j] == '>' || page[j] == '/' || isHTMLSpace(page[j]) {
			return tagEnd(page, j)
		}
		from = i + len("<body")
	}
	if i := indexFold(page, "</head", 0); i >= 0 {
		if k := bytes.IndexByte(page[i:], '>'); k >= 0 {
			return i + k + 1
		}
	}
	return 0
}

// tagEnd is the index just after the first '>' at or after from that is not inside a quoted attribute value
// (x-data="{a: b > c}" keeps going); len(page) when there is none.
func tagEnd(page []byte, from int) int {
	var quote byte
	for k := from; k < len(page); k++ {
		switch c := page[k]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return k + 1
		}
	}
	return len(page)
}

func isHTMLSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }
