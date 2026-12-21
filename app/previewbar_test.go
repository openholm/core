package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"openholm.com/core/module"
	"openholm.com/core/preview"
)

// barUser adds an account and returns its id.
func barUser(t *testing.T, e *previewEnv, email, name string) int64 {
	t.Helper()
	u, err := e.a.auth.CreateUser(context.Background(), email, name, "correct horse battery staple", false)
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

// shareBy is a 72 h share link of entry by the user (0: none).
func shareBy(t *testing.T, e *previewEnv, entry string, by int64, showContact bool) string {
	t.Helper()
	raw, err := e.a.previews.Create(context.Background(), e.s1.ID, "notes.note", entry, preview.KindShare, 72*time.Hour, by, showContact)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func previewBody(t *testing.T, e *previewEnv, raw string) string {
	t.Helper()
	rec := get(e.a, "one.localhost:8080", "/_preview/"+raw)
	if rec.Code != 200 {
		t.Fatalf("preview = %d %s", rec.Code, rec.Body)
	}
	return rec.Body.String()
}

func TestGuestBarOnShareLink(t *testing.T) {
	e := newPreviewEnv(t, false)
	put(t, e.a, e.s1.ID, "general", `{"timeZone":"Europe/Kyiv"}`)
	ann := barUser(t, e, "ann@example.com", "Ann")
	body := previewBody(t, e, shareBy(t, e, "n1", ann, true))
	// now is 2026-11-16 10:00 UTC; 72 h later is 2026-11-19 12:00 in Kyiv (UTC+2).
	for _, want := range []string{
		`class="openholm-preview-bar"`,
		`This is a draft, not the live page. The link works until 2026-11-19 12:00.`,
		`Feedback: Ann, <a href="mailto:ann@example.com">ann@example.com</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in\n%s", want, body)
		}
	}
	bar, open, content := strings.Index(body, "openholm-preview-bar"), strings.Index(body, "<body>"), strings.Index(body, "<p>draft words")
	if !(open >= 0 && open < bar && bar < content) {
		t.Errorf("bar at %d, <body> at %d, content at %d:\n%s", bar, open, content, body)
	}
}

func TestGuestBarNotOnPanelOrPublic(t *testing.T) {
	e := newPreviewEnv(t, false)
	body := previewBody(t, e, e.token(t, e.s1.ID, "n1", preview.KindPanel, time.Hour))
	if strings.Contains(body, "openholm-preview-bar") || !strings.Contains(body, "bridge.js") {
		t.Errorf("panel preview: want the bridge and no bar:\n%s", body)
	}
	pub := get(e.a, "one.localhost:8080", "/n/n1").Body.String()
	if strings.Contains(pub, "openholm-preview-bar") {
		t.Errorf("public page has the bar:\n%s", pub)
	}
}

func TestGuestBarHidesContact(t *testing.T) {
	for _, tc := range []struct {
		name string
		link func(t *testing.T, e *previewEnv) string
	}{
		{"unchecked", func(t *testing.T, e *previewEnv) string {
			return shareBy(t, e, "n1", barUser(t, e, "ann@example.com", "Ann"), false)
		}},
		{"no author", func(t *testing.T, e *previewEnv) string { return shareBy(t, e, "n1", 0, true) }},
		{"disabled", func(t *testing.T, e *previewEnv) string {
			id := barUser(t, e, "ann@example.com", "Ann")
			if err := e.a.auth.SetDisabled(context.Background(), id, true); err != nil {
				t.Fatal(err)
			}
			return shareBy(t, e, "n1", id, true)
		}},
		{"deleted", func(t *testing.T, e *previewEnv) string {
			id := barUser(t, e, "ann@example.com", "Ann")
			raw := shareBy(t, e, "n1", id, true)
			if _, err := e.a.db.ExecContext(context.Background(), "DELETE FROM core_users WHERE id = ?", id); err != nil {
				t.Fatal(err)
			}
			return raw
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newPreviewEnv(t, false)
			body := previewBody(t, e, tc.link(t, e))
			if !strings.Contains(body, "This is a draft, not the live page.") {
				t.Errorf("no draft line:\n%s", body)
			}
			if strings.Contains(body, "Feedback:") || strings.Contains(body, "mailto:") {
				t.Errorf("contact shown:\n%s", body)
			}
		})
	}
}

func TestGuestBarOneContactPart(t *testing.T) {
	e := newPreviewEnv(t, false)
	body := previewBody(t, e, shareBy(t, e, "n1", barUser(t, e, "ann@example.com", ""), true))
	if !strings.Contains(body, `Feedback: <a href="mailto:ann@example.com">ann@example.com</a>`) {
		t.Errorf("want the email alone:\n%s", body)
	}
}

func TestGuestBarLocale(t *testing.T) {
	e := newPreviewEnv(t, false)
	e.coll.entries["n2"] = module.Entry{ID: "n2", SiteID: e.s1.ID, Locale: "uk", Slug: "n2", Status: "draft",
		Fields: json.RawMessage(`{"text":"chernetka"}`)}
	body := previewBody(t, e, shareBy(t, e, "n2", barUser(t, e, "ann@example.com", "Ann"), true))
	for _, want := range []string{"Це чернетка, а не опублікована сторінка. Посилання діє до 2026-11-19 10:00.", "Відгуки: Ann, "} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in\n%s", want, body)
		}
	}
}

func TestGuestBarThemeStringWins(t *testing.T) {
	th := testTheme(t, "tb", map[string]string{"i18n/en.json": `{"preview.bar.draft": "Theme draft until {expiresAt}"}`})
	e := newPreviewEnvWith(t, noteMod{}, th, "tb")
	body := previewBody(t, e, shareBy(t, e, "n1", 0, true))
	if !strings.Contains(body, "Theme draft until 2026-11-19 10:00") {
		t.Errorf("want the theme's string:\n%s", body)
	}
}

func TestGuestBarEscapes(t *testing.T) {
	e := newPreviewEnv(t, false)
	body := previewBody(t, e, shareBy(t, e, "n1", barUser(t, e, "ann@example.com", `<b>"Ann"&`), true))
	if !strings.Contains(body, "&lt;b&gt;&#34;Ann&#34;&amp;") || strings.Contains(body, `<b>"Ann"`) {
		t.Errorf("name not escaped:\n%s", body)
	}
}

func TestGuestBarBodyTag(t *testing.T) {
	e := newPreviewEnvWith(t, noteMod{body: `<BODY class="x">`}, testdataTheme(), "t")
	body := previewBody(t, e, shareBy(t, e, "n1", 0, true))
	if !strings.Contains(body, `<BODY class="x"><div class="openholm-preview-bar"`) {
		t.Errorf("bar not right after the body tag:\n%s", body)
	}
}

func TestGuestBarThemeTemplate(t *testing.T) {
	e := newPreviewEnvWith(t, noteMod{bar: `<div class="mine">{{.Name}} {{.ExpiresAt}} {{.T "preview.bar.contact"}}</div>`}, testdataTheme(), "t")
	body := previewBody(t, e, shareBy(t, e, "n1", barUser(t, e, "ann@example.com", "Ann"), true))
	if !strings.Contains(body, `<div class="mine">Ann 2026-11-19 10:00 Feedback: {contact}</div>`) || strings.Contains(body, "openholm-preview-bar") {
		t.Errorf("want the theme's bar only:\n%s", body)
	}

	broken := newPreviewEnvWith(t, noteMod{bar: `<div class="mine">{{.Missing.Field}}</div>`}, testdataTheme(), "t")
	body = previewBody(t, broken, shareBy(t, broken, "n1", 0, true))
	if !strings.Contains(body, `class="openholm-preview-bar"`) {
		t.Errorf("a failing theme bar: want the core bar:\n%s", body)
	}
}

func TestGuestBarBodyTagQuotedGT(t *testing.T) {
	e := newPreviewEnvWith(t, noteMod{body: `<body x-data="{s:false}" @scroll.window="s = scrollY > 50" data-y='a>b'>`}, testdataTheme(), "t")
	body := previewBody(t, e, shareBy(t, e, "n1", 0, true))
	if !strings.Contains(body, `data-y='a>b'><div class="openholm-preview-bar"`) {
		t.Errorf("bar not after the whole body tag:\n%s", body)
	}
}
