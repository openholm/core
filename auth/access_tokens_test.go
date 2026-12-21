package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"
)

func mustToken(t *testing.T, s *Store, in NewAccessToken) (AccessToken, string) {
	t.Helper()
	tok, secret, err := s.CreateAccessToken(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return tok, secret
}

func TestAccessTokenCreateVerify(t *testing.T) {
	ctx := context.Background()
	s, b, _ := testStore(t)
	u := mustUser(t, s, "a@b.c", false)
	tok, secret := mustToken(t, s, NewAccessToken{UserID: u.ID, Name: "  laptop  ", AllSites: true, MayPublish: true})

	if !strings.HasPrefix(secret, "openholm_pat_") || len(secret) != 13+52 {
		t.Fatalf("secret %q: bad shape", secret)
	}
	if tok.Name != "laptop" || tok.Prefix != secret[:17] || !tok.AllSites || !tok.MayPublish {
		t.Errorf("created token: %+v", tok)
	}

	var hash, prefix string
	if err := b.QueryRow("SELECT hash, prefix FROM core_access_tokens WHERE id = ?", tok.ID).Scan(&hash, &prefix); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(secret))
	if hash != hex.EncodeToString(sum[:]) {
		t.Errorf("hash %q is not the sha256 hex of the secret", hash)
	}
	if prefix != secret[:17] {
		t.Errorf("prefix %q", prefix)
	}
	var n int
	b.QueryRow("SELECT count(*) FROM core_access_tokens WHERE hash = ? OR prefix = ? OR name = ?", secret, secret, secret).Scan(&n)
	if n != 0 {
		t.Error("secret is stored")
	}

	gotU, gotT, err := s.VerifyAccessToken(ctx, secret)
	if err != nil {
		t.Fatal(err)
	}
	if gotU.ID != u.ID || gotT.ID != tok.ID || gotT.UserID != u.ID || gotT.Name != "laptop" {
		t.Errorf("verify: user %+v token %+v", gotU, gotT)
	}
}

func TestAccessTokenInvalid(t *testing.T) {
	ctx := context.Background()
	s, _, now := testStore(t)
	u := mustUser(t, s, "a@b.c", false)
	off := mustUser(t, s, "off@b.c", false)

	_, good := mustToken(t, s, NewAccessToken{UserID: u.ID, Name: "good", AllSites: true})
	if _, _, err := s.VerifyAccessToken(ctx, good); err != nil {
		t.Fatalf("good token: %v", err)
	}
	revoked, revSecret := mustToken(t, s, NewAccessToken{UserID: u.ID, Name: "revoked", AllSites: true})
	if err := s.RevokeAccessToken(ctx, revoked.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	soon := now.Add(time.Hour)
	_, expSecret := mustToken(t, s, NewAccessToken{UserID: u.ID, Name: "expired", AllSites: true, ExpiresAt: &soon})
	_, offSecret := mustToken(t, s, NewAccessToken{UserID: off.ID, Name: "off", AllSites: true})
	if _, _, err := s.VerifyAccessToken(ctx, offSecret); err != nil {
		t.Fatalf("enabled user: %v", err)
	}
	if err := s.SetDisabled(ctx, off.ID, true); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * time.Hour)

	flip := []byte(good)
	flip[len(flip)-1] ^= 1
	cases := map[string]string{
		"wrong":         "openholm_pat_" + strings.Repeat("A", 52),
		"flipped":       string(flip),
		"revoked":       revSecret,
		"expired":       expSecret,
		"disabled user": offSecret,
		"malformed":     "abc",
		"no prefix":     strings.TrimPrefix(good, "openholm_pat_"),
		"empty":         "",
	}
	for name, secret := range cases {
		if _, _, err := s.VerifyAccessToken(ctx, secret); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%s: %v, want ErrInvalidToken", name, err)
		}
	}
	if _, _, err := s.VerifyAccessToken(ctx, good); err != nil {
		t.Errorf("good token after clock moved: %v", err)
	}
}

func TestAccessTokenNames(t *testing.T) {
	ctx := context.Background()
	s, _, _ := testStore(t)
	a := mustUser(t, s, "a@b.c", false)
	b := mustUser(t, s, "b@b.c", false)

	first, _ := mustToken(t, s, NewAccessToken{UserID: a.ID, Name: "ci"})
	if _, _, err := s.CreateAccessToken(ctx, NewAccessToken{UserID: a.ID, Name: " ci "}); !errors.Is(err, ErrTokenNameTaken) {
		t.Errorf("duplicate name: %v, want ErrTokenNameTaken", err)
	}
	if _, _, err := s.CreateAccessToken(ctx, NewAccessToken{UserID: b.ID, Name: "ci"}); err != nil {
		t.Errorf("same name for another user: %v", err)
	}
	for _, name := range []string{"", "   ", strings.Repeat("x", 81), strings.Repeat("é", 81)} {
		if _, _, err := s.CreateAccessToken(ctx, NewAccessToken{UserID: a.ID, Name: name}); !errors.Is(err, ErrTokenName) {
			t.Errorf("name of %d runes: %v, want ErrTokenName", len([]rune(name)), err)
		}
	}
	if _, _, err := s.CreateAccessToken(ctx, NewAccessToken{UserID: a.ID, Name: strings.Repeat("é", 80)}); err != nil {
		t.Errorf("80 runes: %v", err)
	}

	// AccessTokenNames includes revoked tokens and skips unknown ids.
	if err := s.RevokeAccessToken(ctx, first.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	names, err := s.AccessTokenNames(ctx, []int64{first.ID, 9999})
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 1 || names[first.ID] != "ci" {
		t.Errorf("names: %v", names)
	}
	if names, err := s.AccessTokenNames(ctx, nil); err != nil || len(names) != 0 {
		t.Errorf("no ids: %v, %v", names, err)
	}
}

func TestAccessTokenNameReusableAfterRevoke(t *testing.T) {
	ctx := context.Background()
	s, _, _ := testStore(t)
	u := mustUser(t, s, "a@b.c", false)

	old, _ := mustToken(t, s, NewAccessToken{UserID: u.ID, Name: "X"})
	if err := s.RevokeAccessToken(ctx, old.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	again, _, err := s.CreateAccessToken(ctx, NewAccessToken{UserID: u.ID, Name: "X"})
	if err != nil {
		t.Fatalf("reuse revoked name: %v", err)
	}
	if again.ID == old.ID {
		t.Errorf("reuse returned the old row")
	}
	// Two live tokens still may not share a name.
	if _, _, err := s.CreateAccessToken(ctx, NewAccessToken{UserID: u.ID, Name: "X"}); !errors.Is(err, ErrTokenNameTaken) {
		t.Errorf("second live X: %v, want ErrTokenNameTaken", err)
	}
}

func TestAccessTokenListHidesOld(t *testing.T) {
	ctx := context.Background()
	s, _, now := testStore(t)
	u := mustUser(t, s, "a@b.c", false)

	old, _ := mustToken(t, s, NewAccessToken{UserID: u.ID, Name: "old"})
	recent, _ := mustToken(t, s, NewAccessToken{UserID: u.ID, Name: "recent"})
	live, _ := mustToken(t, s, NewAccessToken{UserID: u.ID, Name: "live"})
	if err := s.RevokeAccessToken(ctx, old.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(2 * 24 * time.Hour)
	if err := s.RevokeAccessToken(ctx, recent.ID, u.ID); err != nil {
		t.Fatal(err)
	}
	exp := now.Add(time.Hour)
	expired, _ := mustToken(t, s, NewAccessToken{UserID: u.ID, Name: "expired", ExpiresAt: &exp})

	ids := func() map[int64]bool {
		list, err := s.ListAccessTokens(ctx, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		m := map[int64]bool{}
		for _, tk := range list {
			m[tk.ID] = true
		}
		return m
	}
	*now = t0.Add(29 * 24 * time.Hour)
	if m := ids(); !m[old.ID] || !m[recent.ID] || !m[live.ID] || !m[expired.ID] {
		t.Errorf("29 days after the first revoke: %v", m)
	}
	*now = t0.Add(31 * 24 * time.Hour)
	if m := ids(); m[old.ID] || !m[recent.ID] || !m[live.ID] || !m[expired.ID] {
		t.Errorf("31 days after the first revoke: %v", m)
	}
	*now = t0.Add(2*24*time.Hour + time.Hour + 31*24*time.Hour)
	if m := ids(); m[expired.ID] || m[recent.ID] || !m[live.ID] {
		t.Errorf("31 days after expiry: %v", m)
	}
}

func TestAccessTokenListOrderAndScope(t *testing.T) {
	ctx := context.Background()
	s, _, now := testStore(t)
	a := mustUser(t, s, "a@b.c", false)
	b := mustUser(t, s, "b@b.c", false)
	t1, _ := mustToken(t, s, NewAccessToken{UserID: a.ID, Name: "one"})
	*now = now.Add(time.Minute)
	t2, _ := mustToken(t, s, NewAccessToken{UserID: b.ID, Name: "two"})
	*now = now.Add(time.Minute)
	t3, _ := mustToken(t, s, NewAccessToken{UserID: a.ID, Name: "three"})

	all, err := s.ListAccessTokens(ctx, 0)
	if err != nil || len(all) != 3 || all[0].ID != t3.ID || all[1].ID != t2.ID || all[2].ID != t1.ID {
		t.Errorf("all users, newest first: %+v, %v", all, err)
	}
	mine, err := s.ListAccessTokens(ctx, a.ID)
	if err != nil || len(mine) != 2 || mine[0].ID != t3.ID || mine[1].ID != t1.ID {
		t.Errorf("one user: %+v, %v", mine, err)
	}
}

func TestAccessTokenRevokeOwnOnly(t *testing.T) {
	ctx := context.Background()
	s, _, _ := testStore(t)
	a := mustUser(t, s, "a@b.c", false)
	b := mustUser(t, s, "b@b.c", false)
	tok, secret := mustToken(t, s, NewAccessToken{UserID: a.ID, Name: "mine"})

	if err := s.RevokeAccessToken(ctx, tok.ID, b.ID); !errors.Is(err, ErrTokenNotFound) {
		t.Errorf("other user: %v, want ErrTokenNotFound", err)
	}
	if _, _, err := s.VerifyAccessToken(ctx, secret); err != nil {
		t.Errorf("token must survive a foreign revoke: %v", err)
	}
	if err := s.RevokeAccessToken(ctx, 9999, 0); !errors.Is(err, ErrTokenNotFound) {
		t.Errorf("unknown id: %v, want ErrTokenNotFound", err)
	}
	if err := s.RevokeAccessToken(ctx, tok.ID, 0); err != nil {
		t.Errorf("user 0 revokes any: %v", err)
	}
	if _, _, err := s.VerifyAccessToken(ctx, secret); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("after revoke: %v", err)
	}
}

func TestAccessTokenTouchOncePerMinute(t *testing.T) {
	ctx := context.Background()
	s, _, now := testStore(t)
	u := mustUser(t, s, "a@b.c", false)
	tok, secret := mustToken(t, s, NewAccessToken{UserID: u.ID, Name: "t"})
	seen := func() (time.Time, string) {
		_, got, err := s.VerifyAccessToken(ctx, secret)
		if err != nil {
			t.Fatal(err)
		}
		if got.LastUsedAt == nil {
			return time.Time{}, got.LastUsedIP
		}
		return *got.LastUsedAt, got.LastUsedIP
	}
	if at, _ := seen(); !at.IsZero() {
		t.Fatalf("fresh token has last_used_at %v", at)
	}
	due := func() bool {
		t.Helper()
		_, got, err := s.VerifyAccessToken(ctx, secret)
		if err != nil {
			t.Fatal(err)
		}
		return s.TouchDue(got)
	}
	if !due() {
		t.Errorf("fresh token: TouchDue = false")
	}

	if err := s.TouchAccessToken(ctx, tok.ID, "1.1.1.1"); err != nil {
		t.Fatal(err)
	}
	first := *now
	if at, ip := seen(); !at.Equal(first) || ip != "1.1.1.1" {
		t.Fatalf("first touch: %v %q", at, ip)
	}
	*now = now.Add(30 * time.Second)
	if err := s.TouchAccessToken(ctx, tok.ID, "2.2.2.2"); err != nil {
		t.Fatal(err)
	}
	if at, ip := seen(); !at.Equal(first) || ip != "1.1.1.1" {
		t.Errorf("touch within a minute wrote: %v %q", at, ip)
	}
	if due() {
		t.Errorf("used 30s ago: TouchDue = true")
	}
	*now = now.Add(31 * time.Second)
	if !due() {
		t.Errorf("used 61s ago: TouchDue = false")
	}
	if err := s.TouchAccessToken(ctx, tok.ID, "2.2.2.2"); err != nil {
		t.Fatal(err)
	}
	if at, ip := seen(); !at.Equal(*now) || ip != "2.2.2.2" {
		t.Errorf("touch after a minute: %v %q", at, ip)
	}
}

func TestAccessTokenReaches(t *testing.T) {
	ctx := context.Background()
	s, b, _ := testStore(t)
	u := mustUser(t, s, "a@b.c", false)
	for _, id := range []int{1, 2, 3} {
		if _, err := b.Exec("INSERT INTO core_sites (id, name, default_locale, theme, created_at) VALUES (?, 's', 'en', 't', ?)",
			id, s.stamp()); err != nil {
			t.Fatal(err)
		}
	}

	all, _ := mustToken(t, s, NewAccessToken{UserID: u.ID, Name: "all", AllSites: true})
	if !all.Reaches(1) || !all.Reaches(999) {
		t.Error("all-sites token must reach any site")
	}
	some, secret := mustToken(t, s, NewAccessToken{UserID: u.ID, Name: "some", Sites: []int64{2, 3, 2}})
	if !some.Reaches(2) || !some.Reaches(3) || some.Reaches(1) {
		t.Errorf("chosen sites: %+v", some.Sites)
	}
	_, got, err := s.VerifyAccessToken(ctx, secret)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Sites) != 2 || !got.Reaches(2) || got.Reaches(1) {
		t.Errorf("verified sites: %v", got.Sites)
	}
	list, err := s.ListAccessTokens(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tk := range list {
		if tk.ID == some.ID && (len(tk.Sites) != 2 || tk.Sites[0] != 2 || tk.Sites[1] != 3) {
			t.Errorf("listed sites: %v", tk.Sites)
		}
	}

	if _, err := b.Exec("DELETE FROM core_sites WHERE id = 3"); err != nil {
		t.Fatal(err)
	}
	var n int
	b.QueryRow("SELECT count(*) FROM core_access_token_sites WHERE site_id = 3").Scan(&n)
	if n != 0 {
		t.Error("site row survived the site")
	}
	if _, got, _ = s.VerifyAccessToken(ctx, secret); got.Reaches(3) || !got.Reaches(2) {
		t.Errorf("after site delete: %v", got.Sites)
	}

	if _, _, err := s.CreateAccessToken(ctx, NewAccessToken{UserID: u.ID, Name: "bad", Sites: []int64{404}}); err == nil {
		t.Error("unknown site accepted")
	}
	var c int
	b.QueryRow("SELECT count(*) FROM core_access_tokens WHERE name = 'bad'").Scan(&c)
	if c != 0 {
		t.Error("failed create left a token row")
	}
}

func TestAccessTokenMaySettingsRoundTrip(t *testing.T) {
	ctx := context.Background()
	s, b, _ := testStore(t)
	u := mustUser(t, s, "a@b.c", false)
	on, onSecret := mustToken(t, s, NewAccessToken{UserID: u.ID, Name: "on", AllSites: true, MaySettings: true})
	off, offSecret := mustToken(t, s, NewAccessToken{UserID: u.ID, Name: "off", AllSites: true})
	if !on.MaySettings || off.MaySettings {
		t.Fatalf("created: on %v, off %v", on.MaySettings, off.MaySettings)
	}
	// An old row, written before the grant existed, reads false.
	if _, err := b.Exec("UPDATE core_access_tokens SET may_settings = FALSE WHERE id = ?", off.ID); err != nil {
		t.Fatal(err)
	}
	for secret, want := range map[string]bool{onSecret: true, offSecret: false} {
		_, got, err := s.VerifyAccessToken(ctx, secret)
		if err != nil {
			t.Fatal(err)
		}
		if got.MaySettings != want {
			t.Errorf("verify: MaySettings = %v, want %v", got.MaySettings, want)
		}
	}
	list, err := s.ListAccessTokens(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]bool{}
	for _, tk := range list {
		byName[tk.Name] = tk.MaySettings
	}
	if !byName["on"] || byName["off"] {
		t.Errorf("list: %v", byName)
	}
}
