package preview

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"openholm.com/core/db"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
	"openholm.com/core/site"
)

var t0 = time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)

// newStore returns a Store over a migrated temp DB with two sites; now is t0 until moved.
func newStore(t *testing.T) (*Store, *time.Time, site.Site, site.Site) {
	t.Helper()
	ctx := context.Background()
	b, err := db.Open(ctx, db.Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
		t.Fatal(err)
	}
	sites := site.NewStore(b)
	s1, err := sites.Create(ctx, site.CreateInput{Name: "one", Host: "one.localhost", DefaultLocale: "en", Theme: "t"})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := sites.Create(ctx, site.CreateInput{Name: "two", Host: "two.localhost", DefaultLocale: "en", Theme: "t"})
	if err != nil {
		t.Fatal(err)
	}
	now := t0
	return NewStore(b, func() time.Time { return now }), &now, s1, s2
}

func TestCreateResolve(t *testing.T) {
	st, now, s1, _ := newStore(t)
	ctx := context.Background()
	raw, err := st.Create(ctx, s1.ID, "pages.page", "e1", KindPanel, time.Hour, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 43 {
		t.Errorf("raw token %q: want 43 base64url chars", raw)
	}
	tok, err := st.Resolve(ctx, raw, *now)
	if err != nil {
		t.Fatal(err)
	}
	if tok.SiteID != s1.ID || tok.Type != "pages.page" || tok.EntryID != "e1" || tok.Kind != KindPanel ||
		!tok.ExpiresAt.Equal(t0.Add(time.Hour)) || tok.CreatedBy != nil || tok.ID == raw {
		t.Errorf("token = %+v", tok)
	}
	// Expiry is exclusive: at expires_at the token is dead.
	if _, err := st.Resolve(ctx, raw, t0.Add(time.Hour)); !errors.Is(err, ErrExpired) {
		t.Errorf("at expiry: err = %v, want ErrExpired", err)
	}
	for _, bad := range []string{"", "nope", raw + "x", "../../etc/passwd"} {
		if _, err := st.Resolve(ctx, bad, *now); !errors.Is(err, ErrExpired) {
			t.Errorf("Resolve(%q) err = %v, want ErrExpired", bad, err)
		}
	}
}

func TestCreateRefusesBadInput(t *testing.T) {
	st, _, s1, _ := newStore(t)
	ctx := context.Background()
	if _, err := st.Create(ctx, s1.ID, "pages.page", "e1", "forever", time.Hour, 0, true); err == nil {
		t.Error("unknown kind accepted")
	}
	if _, err := st.Create(ctx, s1.ID, "pages.page", "e1", KindShare, 0, 0, true); err == nil {
		t.Error("zero ttl accepted")
	}
}

func TestListAndRevoke(t *testing.T) {
	st, now, s1, s2 := newStore(t)
	ctx := context.Background()
	mk := func(siteID int64, entry, kind string, ttl time.Duration) string {
		t.Helper()
		raw, err := st.Create(ctx, siteID, "pages.page", entry, kind, ttl, 0, true)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	mk(s1.ID, "e1", KindPanel, time.Hour) // panel tokens are not listed
	short := mk(s1.ID, "e1", KindShare, 24*time.Hour)
	*now = t0.Add(time.Minute)
	long := mk(s1.ID, "e1", KindShare, 72*time.Hour)
	mk(s1.ID, "e2", KindShare, 24*time.Hour) // other entry
	mk(s2.ID, "e1", KindShare, 24*time.Hour) // other site
	list, err := st.List(ctx, s1.ID, "pages.page", "e1")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ExpiresAt.Before(list[1].ExpiresAt) || list[0].Kind != KindShare {
		t.Fatalf("list = %+v", list)
	}
	longTok, _ := st.Resolve(ctx, long, *now)
	if list[0].ID != longTok.ID {
		t.Errorf("list[0] = %+v, want the newest", list[0])
	}

	// Revoke is scoped to the site and kills the token.
	if err := st.Revoke(ctx, s2.ID, longTok.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoke via other site: err = %v, want ErrNotFound", err)
	}
	if err := st.Revoke(ctx, s1.ID, longTok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Resolve(ctx, long, *now); !errors.Is(err, ErrExpired) {
		t.Errorf("revoked: err = %v, want ErrExpired", err)
	}
	if err := st.Revoke(ctx, s1.ID, longTok.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second revoke: err = %v, want ErrNotFound", err)
	}

	// An expired share link drops out of the list.
	*now = t0.Add(25 * time.Hour)
	if _, err := st.Resolve(ctx, short, *now); !errors.Is(err, ErrExpired) {
		t.Errorf("expired: err = %v", err)
	}
	if list, _ := st.List(ctx, s1.ID, "pages.page", "e1"); len(list) != 0 {
		t.Errorf("list after expiry and revoke = %+v", list)
	}
}

func TestBridgeScriptSize(t *testing.T) {
	if n := len(Bridge); n == 0 || n > 7168 {
		t.Errorf("bridge.js is %d bytes, want 1..7168", n)
	}
	if len(BridgeVersion) != 12 {
		t.Errorf("BridgeVersion = %q", BridgeVersion)
	}
	// No way out of the preview: clicks, middle clicks and form submits are all stopped.
	for _, want := range []string{`addEventListener("click", click, true)`, `addEventListener("auxclick", click, true)`,
		`addEventListener("submit", function (e) { e.preventDefault(); }, true)`} {
		if !strings.Contains(string(Bridge), want) {
			t.Errorf("bridge.js lacks %s", want)
		}
	}
}

// The tag on the selected block: the label the admin sends, set as text, and the three actions it posts back
// (hidden when the admin says the user cannot edit).
func TestBridgeDrawsTagWithLabel(t *testing.T) {
	js := string(Bridge)
	for _, want := range []string{
		`d.kind === "openholm-highlight"`, `typeof d.label === "string"`, `typeof d.actions === "boolean"`, `.textContent = `,
		`"Insert block above"`, `"Move"`, `"Delete block"`,
		`kind: "openholm-action"`, `"insert-above"`, `"move"`, `"delete"`, `dashed`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("bridge.js lacks %q", want)
		}
	}
	// Labels come from the admin: never parsed as markup.
	for _, bad := range []string{"innerHTML", "insertAdjacentHTML", "outerHTML"} {
		if strings.Contains(js, bad) {
			t.Errorf("bridge.js uses %s", bad)
		}
	}
}

func TestShowContactStored(t *testing.T) {
	st, _, s1, _ := newStore(t)
	ctx := context.Background()
	hidden, err := st.Create(ctx, s1.ID, "pages.page", "e1", KindShare, 24*time.Hour, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := st.Resolve(ctx, hidden, t0)
	if err != nil || tok.ShowContact {
		t.Fatalf("resolve hidden = %+v %v, want ShowContact false", tok, err)
	}
	list, err := st.List(ctx, s1.ID, "pages.page", "e1")
	if err != nil || len(list) != 1 || list[0].ShowContact {
		t.Fatalf("list = %+v %v, want one link with ShowContact false", list, err)
	}
	shown, err := st.Create(ctx, s1.ID, "pages.page", "e1", KindShare, 24*time.Hour, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	if tok, err := st.Resolve(ctx, shown, t0); err != nil || !tok.ShowContact {
		t.Fatalf("resolve shown = %+v %v, want ShowContact true", tok, err)
	}
}

func TestListReturnsRawWithKey(t *testing.T) {
	st, _, s1, _ := newStore(t)
	st.SetKey(bytes.Repeat([]byte{1}, 32))
	ctx := context.Background()
	raw, err := st.Create(ctx, s1.ID, "pages.page", "e1", KindShare, 24*time.Hour, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	list, err := st.List(ctx, s1.ID, "pages.page", "e1")
	if err != nil || len(list) != 1 || list[0].Raw != raw {
		t.Fatalf("list = %+v %v, want Raw %q", list, err, raw)
	}
	// Resolve by the raw token still works.
	if _, err := st.Resolve(ctx, raw, t0); err != nil {
		t.Fatal(err)
	}
}

func TestListRawWithoutKey(t *testing.T) {
	st, _, s1, _ := newStore(t)
	ctx := context.Background()
	if _, err := st.Create(ctx, s1.ID, "pages.page", "e1", KindShare, 24*time.Hour, 0, true); err != nil {
		t.Fatal(err)
	}
	st.SetKey(bytes.Repeat([]byte{1}, 32))
	if _, err := st.Create(ctx, s1.ID, "pages.page", "e2", KindShare, 24*time.Hour, 0, true); err != nil {
		t.Fatal(err)
	}
	list, err := st.List(ctx, s1.ID, "pages.page", "e1")
	if err != nil || len(list) != 1 || list[0].Raw != "" {
		t.Fatalf("made without a key: list = %+v %v, want no Raw", list, err)
	}
	st.SetKey(bytes.Repeat([]byte{2}, 32)) // another key: cannot open
	list, err = st.List(ctx, s1.ID, "pages.page", "e2")
	if err != nil || len(list) != 1 || list[0].Raw != "" {
		t.Fatalf("other key: list = %+v %v, want no Raw and no error", list, err)
	}
}
