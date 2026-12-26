package auth

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/db/dbtest"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
	"openholm.com/core/module"
)

const goodPw = "correct horse battery"

var t0 = time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)

// testStore returns a Store over a migrated temp DB with a controllable clock.
func testStore(t *testing.T) (*Store, *bun.DB, *time.Time) {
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
	now := t0
	s := NewStore(b)
	s.now = func() time.Time { return now }
	return s, b, &now
}

func mustUser(t *testing.T, s *Store, email string, owner bool) User {
	t.Helper()
	u, err := s.CreateUser(context.Background(), email, "", goodPw, owner)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestHashAndVerify(t *testing.T) {
	h, err := HashPassword(goodPw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("hash = %q", h)
	}
	if !VerifyPassword(h, goodPw) {
		t.Error("right password rejected")
	}
	if VerifyPassword(h, "wrong horse battery") {
		t.Error("wrong password accepted")
	}
	if VerifyPassword("garbage", goodPw) {
		t.Error("garbage hash accepted")
	}
}

func TestPasswordLimits(t *testing.T) {
	if err := CheckPasswordRules(strings.Repeat("я", 11)); !errors.Is(err, ErrWeakPassword) {
		t.Errorf("11 runes: %v", err)
	}
	if err := CheckPasswordRules(strings.Repeat("я", 12)); err != nil {
		t.Errorf("12 runes: %v", err)
	}
	if err := CheckPasswordRules(strings.Repeat("a", 1024)); err != nil {
		t.Errorf("1024 bytes: %v", err)
	}
	if err := CheckPasswordRules(strings.Repeat("a", 1025)); !errors.Is(err, ErrWeakPassword) {
		t.Errorf("1025 bytes: %v", err)
	}
}

func TestEmailNormalized(t *testing.T) {
	ctx := context.Background()
	s, _, _ := testStore(t)
	u, err := s.CreateUser(ctx, " Alex@Site.TEST ", "", goodPw, false)
	if err != nil {
		t.Fatal(err)
	}
	if u.Email != "alex@site.test" {
		t.Errorf("email = %q", u.Email)
	}
	got, err := s.Authenticate(ctx, "alex@site.test ", goodPw)
	if err != nil || got.ID != u.ID {
		t.Fatalf("authenticate: %v, %+v", err, got)
	}
	if _, err := s.CreateUser(ctx, "ALEX@site.test", "", goodPw, false); !errors.Is(err, ErrEmailTaken) {
		t.Errorf("second create: %v", err)
	}
}

func TestCreateUserWeakPassword(t *testing.T) {
	s, _, _ := testStore(t)
	if _, err := s.CreateUser(context.Background(), "a@b.c", "", "short", false); !errors.Is(err, ErrWeakPassword) {
		t.Errorf("got %v", err)
	}
}

func TestAuthenticateBad(t *testing.T) {
	ctx := context.Background()
	s, _, _ := testStore(t)
	mustUser(t, s, "a@b.c", true)
	if _, err := s.Authenticate(ctx, "a@b.c", "wrong horse battery"); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("wrong pw: %v", err)
	}
	if _, err := s.Authenticate(ctx, "nobody@b.c", goodPw); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("unknown: %v", err)
	}
}

func TestAuthenticateDisabled(t *testing.T) {
	ctx := context.Background()
	s, _, _ := testStore(t)
	mustUser(t, s, "owner@b.c", true)
	u := mustUser(t, s, "a@b.c", false)
	if err := s.SetDisabled(ctx, u.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(ctx, "a@b.c", goodPw); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("got %v", err)
	}
}

func TestLastOwner(t *testing.T) {
	ctx := context.Background()
	s, _, _ := testStore(t)
	o1 := mustUser(t, s, "o1@b.c", true)
	if err := s.SetOwner(ctx, o1.ID, false); !errors.Is(err, ErrLastOwner) {
		t.Errorf("demote: %v", err)
	}
	if err := s.SetDisabled(ctx, o1.ID, true); !errors.Is(err, ErrLastOwner) {
		t.Errorf("disable: %v", err)
	}
	o2 := mustUser(t, s, "o2@b.c", true)
	if err := s.SetOwner(ctx, o1.ID, false); err != nil {
		t.Errorf("demote with two owners: %v", err)
	}
	// o2 is now the last owner again.
	if err := s.SetDisabled(ctx, o2.ID, true); !errors.Is(err, ErrLastOwner) {
		t.Errorf("disable last: %v", err)
	}
	if err := s.SetOwner(ctx, o1.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDisabled(ctx, o2.ID, true); err != nil {
		t.Errorf("disable with two owners: %v", err)
	}
}

func TestSessionLifecycle(t *testing.T) {
	ctx := context.Background()
	s, _, now := testStore(t)
	u := mustUser(t, s, "a@b.c", false)
	tok, err := s.NewSession(ctx, u.ID, "ua", "1.2.3.4")
	if err != nil {
		t.Fatal(err)
	}
	got, id, err := s.Session(ctx, tok)
	if err != nil || got.ID != u.ID || id == "" {
		t.Fatalf("session: %v %+v %q", err, got, id)
	}
	*now = now.Add(31 * 24 * time.Hour)
	if _, _, err := s.Session(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Errorf("expired: %v", err)
	}
	*now = t0
	if _, _, err := s.Session(ctx, tok); err != nil {
		t.Fatalf("alive again: %v", err)
	}
	if err := s.RevokeSession(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Session(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Errorf("revoked: %v", err)
	}
	if _, _, err := s.Session(ctx, "nonsense"); !errors.Is(err, ErrNoSession) {
		t.Errorf("unknown: %v", err)
	}
}

func TestSessionExtends(t *testing.T) {
	ctx := context.Background()
	s, b, now := testStore(t)
	u := mustUser(t, s, "a@b.c", false)
	tok, _ := s.NewSession(ctx, u.ID, "", "")
	*now = t0.Add(30 * time.Minute)
	if _, _, err := s.Session(ctx, tok); err != nil {
		t.Fatal(err)
	}
	var exp string
	b.QueryRow("SELECT expires_at FROM core_sessions").Scan(&exp)
	if want := t0.Add(SessionTTL).Format(timeLayout); exp != want {
		t.Errorf("within the hour: expires_at = %s, want %s", exp, want)
	}
	*now = t0.Add(2 * time.Hour)
	if _, _, err := s.Session(ctx, tok); err != nil {
		t.Fatal(err)
	}
	b.QueryRow("SELECT expires_at FROM core_sessions").Scan(&exp)
	if want := now.Add(SessionTTL).Format(timeLayout); exp != want {
		t.Errorf("after 2h: expires_at = %s, want %s", exp, want)
	}
	var la *string
	b.QueryRow("SELECT last_active_at FROM core_users").Scan(&la)
	if la == nil || *la != now.Format(timeLayout) {
		t.Errorf("last_active_at = %v", la)
	}
}

func TestDisabledUserSessionDies(t *testing.T) {
	ctx := context.Background()
	s, _, _ := testStore(t)
	mustUser(t, s, "owner@b.c", true)
	u := mustUser(t, s, "a@b.c", false)
	tok, _ := s.NewSession(ctx, u.ID, "", "")
	if _, _, err := s.Session(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDisabled(ctx, u.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Session(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Errorf("got %v", err)
	}
}

func TestSetPasswordRevokes(t *testing.T) {
	ctx := context.Background()
	s, _, _ := testStore(t)
	u := mustUser(t, s, "a@b.c", false)
	t1, _ := s.NewSession(ctx, u.ID, "", "")
	t2, _ := s.NewSession(ctx, u.ID, "", "")
	if err := s.SetPassword(ctx, u.ID, "another long password"); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{t1, t2} {
		if _, _, err := s.Session(ctx, tok); !errors.Is(err, ErrNoSession) {
			t.Errorf("got %v", err)
		}
	}
	if _, err := s.Authenticate(ctx, "a@b.c", "another long password"); err != nil {
		t.Errorf("new password: %v", err)
	}
	if err := s.SetPassword(ctx, u.ID, "short"); !errors.Is(err, ErrWeakPassword) {
		t.Errorf("weak: %v", err)
	}
}

func TestRevokeOthers(t *testing.T) {
	ctx := context.Background()
	s, _, _ := testStore(t)
	u := mustUser(t, s, "a@b.c", false)
	var toks [3]string
	var keep string
	for i := range toks {
		toks[i], _ = s.NewSession(ctx, u.ID, "", "")
		if i == 0 {
			_, keep, _ = s.Session(ctx, toks[0])
		}
	}
	if n, err := s.RevokeOtherSessions(ctx, u.ID, keep); err != nil || n != 2 {
		t.Fatalf("revoked = %d, %v; want 2", n, err)
	}
	if _, _, err := s.Session(ctx, toks[0]); err != nil {
		t.Errorf("kept: %v", err)
	}
	for _, tok := range toks[1:] {
		if _, _, err := s.Session(ctx, tok); !errors.Is(err, ErrNoSession) {
			t.Errorf("other: %v", err)
		}
	}
}

func TestChangePasswordKeepsOneSession(t *testing.T) {
	ctx := context.Background()
	s, _, _ := testStore(t)
	u := mustUser(t, s, "a@b.c", false)
	keepTok, _ := s.NewSession(ctx, u.ID, "", "")
	otherTok, _ := s.NewSession(ctx, u.ID, "", "")
	_, keep, _ := s.Session(ctx, keepTok)
	if err := s.ChangePassword(ctx, u.ID, "short", keep); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("weak: %v", err)
	}
	if err := s.ChangePassword(ctx, u.ID, "another long passphrase", keep); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Session(ctx, keepTok); err != nil {
		t.Errorf("kept session: %v", err)
	}
	if _, _, err := s.Session(ctx, otherTok); !errors.Is(err, ErrNoSession) {
		t.Errorf("other session: %v", err)
	}
	if _, err := s.Authenticate(ctx, "a@b.c", "another long passphrase"); err != nil {
		t.Errorf("new password: %v", err)
	}
	if _, err := s.Authenticate(ctx, "a@b.c", goodPw); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("old password: %v", err)
	}
}

func TestResetTokenSingleUse(t *testing.T) {
	ctx := context.Background()
	s, _, now := testStore(t)
	u := mustUser(t, s, "a@b.c", false)
	sess, _ := s.NewSession(ctx, u.ID, "", "")
	tok, err := s.NewResetToken(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.UseReset(ctx, tok, "brand new password")
	if err != nil || got.ID != u.ID {
		t.Fatalf("use: %v %+v", err, got)
	}
	if _, err := s.Authenticate(ctx, "a@b.c", "brand new password"); err != nil {
		t.Errorf("new password: %v", err)
	}
	if _, _, err := s.Session(ctx, sess); !errors.Is(err, ErrNoSession) {
		t.Errorf("session survived reset: %v", err)
	}
	if _, err := s.UseReset(ctx, tok, "yet another password"); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("reuse: %v", err)
	}
	tok2, _ := s.NewResetToken(ctx, u.ID)
	*now = now.Add(61 * time.Minute)
	if _, err := s.UseReset(ctx, tok2, "yet another password"); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("expired: %v", err)
	}
	// An invite token is not a reset token, and a weak password burns nothing.
	tok3, _ := s.NewResetToken(ctx, u.ID)
	if _, err := s.UseReset(ctx, tok3, "short"); !errors.Is(err, ErrWeakPassword) {
		t.Errorf("weak: %v", err)
	}
	if _, err := s.UseReset(ctx, tok3, "yet another password"); err != nil {
		t.Errorf("token burnt by weak password: %v", err)
	}
}

// A password change makes every outstanding reset link stale, whichever way the password changed.
func TestPasswordChangeDropsResetLinks(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		change func(s *Store, u User) error
	}{
		{"ChangePassword", func(s *Store, u User) error { return s.ChangePassword(ctx, u.ID, "another long passphrase", "keep") }},
		{"SetPassword", func(s *Store, u User) error { return s.SetPassword(ctx, u.ID, "another long passphrase") }},
		{"UseReset of another link", func(s *Store, u User) error {
			other, err := s.NewResetToken(ctx, u.ID)
			if err != nil {
				return err
			}
			_, err = s.UseReset(ctx, other, "another long passphrase")
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := testStore(t)
			u := mustUser(t, s, "a@b.c", false)
			stale, err := s.NewResetToken(ctx, u.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := tc.change(s, u); err != nil {
				t.Fatal(err)
			}
			if _, err := s.UseReset(ctx, stale, "yet another password"); !errors.Is(err, ErrTokenInvalid) {
				t.Errorf("stale reset link after %s: %v, want ErrTokenInvalid", tc.name, err)
			}
		})
	}
}

func TestInviteToken(t *testing.T) {
	ctx := context.Background()
	s, b, now := testStore(t)
	owner := mustUser(t, s, "owner@b.c", true)
	if _, err := b.Exec("INSERT INTO core_sites (id, name, default_locale, theme, created_at) VALUES (7, 's', 'en', 't', '2026-01-01T00:00:00Z')"); err != nil {
		t.Fatal(err)
	}
	inv := Invite{Email: " New@B.C ", SiteID: 7, RoleID: 3, CreatedBy: owner.ID}
	tok, err := s.NewInviteToken(ctx, inv)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.PeekInvite(ctx, tok)
	if err != nil || p.Email != "new@b.c" || p.SiteID != 7 || p.RoleID != 3 || p.CreatedBy != owner.ID {
		t.Fatalf("peek: %v %+v", err, p)
	}
	u, got, err := s.UseInvite(ctx, tok, "Newbie", goodPw)
	if err != nil || u.Email != "new@b.c" || u.Name != "Newbie" || got.SiteID != 7 {
		t.Fatalf("use: %v %+v %+v", err, u, got)
	}
	if _, err := s.Authenticate(ctx, "new@b.c", goodPw); err != nil {
		t.Errorf("authenticate: %v", err)
	}
	if _, _, err := s.UseInvite(ctx, tok, "x", goodPw); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("reuse: %v", err)
	}
	if _, err := s.PeekInvite(ctx, tok); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("peek used: %v", err)
	}
	if _, err := s.PeekInvite(ctx, "nonsense"); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("peek unknown: %v", err)
	}

	tok2, _ := s.NewInviteToken(ctx, Invite{Email: "late@b.c", SiteID: 7, RoleID: 3, CreatedBy: owner.ID})
	*now = now.Add(InviteTTL + time.Second)
	if _, err := s.PeekInvite(ctx, tok2); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("expired peek: %v", err)
	}
	if _, _, err := s.UseInvite(ctx, tok2, "x", goodPw); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("expired: %v", err)
	}
	// A reset token is not an invite.
	rt, _ := s.NewResetToken(ctx, owner.ID)
	if _, err := s.PeekInvite(ctx, rt); !errors.Is(err, ErrTokenInvalid) {
		t.Errorf("reset as invite: %v", err)
	}
}

func TestTokensStoredHashed(t *testing.T) {
	ctx := context.Background()
	s, b, _ := testStore(t)
	u := mustUser(t, s, "a@b.c", false)
	st, _ := s.NewSession(ctx, u.ID, "", "")
	rt, _ := s.NewResetToken(ctx, u.ID)
	it, _ := s.NewInviteToken(ctx, Invite{Email: "x@b.c"})
	for _, c := range []struct{ table, tok string }{
		{"core_sessions", st}, {"core_tokens", rt}, {"core_tokens", it},
	} {
		var n int
		q := "SELECT count(*) FROM " + c.table + " WHERE id = ? OR user_agent = ? OR ip = ?"
		if c.table == "core_tokens" {
			q = "SELECT count(*) FROM core_tokens WHERE id = ? OR email = ? OR purpose = ?"
		}
		if err := b.QueryRow(q, c.tok, c.tok, c.tok).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s holds a raw token", c.table)
		}
	}
	var id string
	b.QueryRow("SELECT id FROM core_sessions").Scan(&id)
	if len(id) != 64 {
		t.Errorf("session id %q is not a sha256 hex", id)
	}
}

func TestThrottle(t *testing.T) {
	now := t0
	th := newTestThrottle(t, func() time.Time { return now })
	fail := func() { th.Fail("a@b.c", "1.1.1.1") }
	for i := 0; i < 4; i++ {
		if w := th.Wait("a@b.c", "9.9.9.9"); w != 0 {
			t.Fatalf("before failure %d: wait %v", i+1, w)
		}
		fail()
	}
	if w := th.Wait("a@b.c", "9.9.9.9"); w != 0 {
		t.Fatalf("after 4 failures: %v", w)
	}
	fail() // 5th
	if w := th.Wait("a@b.c", "9.9.9.9"); w != 15*time.Second {
		t.Errorf("5 failures: %v", w)
	}
	// The wait counts from the last failure.
	now = now.Add(10 * time.Second)
	if w := th.Wait("a@b.c", "9.9.9.9"); w != 5*time.Second {
		t.Errorf("10s later: %v", w)
	}
	now = now.Add(5 * time.Second)
	if w := th.Wait("a@b.c", "9.9.9.9"); w != 0 {
		t.Errorf("15s later: %v", w)
	}
	fail() // 6th
	if w := th.Wait("a@b.c", "9.9.9.9"); w != 30*time.Second {
		t.Errorf("6 failures: %v", w)
	}
	for i := 0; i < 10; i++ {
		now = now.Add(time.Minute)
		fail()
	}
	if w := th.Wait("a@b.c", "9.9.9.9"); w != 5*time.Minute {
		t.Errorf("cap: %v", w)
	}
	now = now.Add(15*time.Minute + time.Second)
	if w := th.Wait("a@b.c", "1.1.1.1"); w != 0 {
		t.Errorf("after the window: %v", w)
	}

	// Success clears the email key; the ip key keeps counting.
	for i := 0; i < 6; i++ {
		fail()
	}
	if th.Wait("a@b.c", "9.9.9.9") == 0 || th.Wait("x@y.z", "1.1.1.1") == 0 {
		t.Fatal("both keys should wait")
	}
	th.Success("a@b.c", "7.7.7.7") // no reserved attempt on that ip: nothing to take back
	if w := th.Wait("a@b.c", "9.9.9.9"); w != 0 {
		t.Errorf("email key after success: %v", w)
	}
	if w := th.Wait("x@y.z", "1.1.1.1"); w == 0 {
		t.Error("ip key cleared by success")
	}
}

func TestThrottleIPOnly(t *testing.T) {
	now := t0
	th := newTestThrottle(t, func() time.Time { return now })
	for i := 0; i < 5; i++ {
		th.FailIP("1.1.1.1")
	}
	if w := th.WaitIP("1.1.1.1"); w != 15*time.Second {
		t.Errorf("5 IP failures: %v", w)
	}
	if w := th.WaitIP("2.2.2.2"); w != 0 {
		t.Errorf("other IP: %v", w)
	}
	// IP failures never count against an email, and the email key is untouched.
	if w := th.Wait("a@b.c", "y"); w != 0 {
		t.Errorf("email on another IP: %v", w)
	}
	if n := throttleRows(t, th.db, "e:a@b.c"); n != 0 {
		t.Error("FailIP wrote an email key")
	}
	now = now.Add(15 * time.Second)
	if w := th.WaitIP("1.1.1.1"); w != 0 {
		t.Errorf("15s later: %v", w)
	}
}

func TestThrottleReserve(t *testing.T) {
	now := t0
	th := newTestThrottle(t, func() time.Time { return now })
	for i := 1; i <= 5; i++ {
		if w := th.Reserve("a@b.c", "1.1.1.1"); w != 0 {
			t.Fatalf("attempt %d: wait %v", i, w)
		}
	}
	if w := th.Reserve("a@b.c", "1.1.1.1"); w != 15*time.Second {
		t.Fatalf("6th attempt: wait %v, want 15s", w)
	}
	// A refused attempt records nothing: the wait still counts from the 5th.
	now = now.Add(15 * time.Second)
	if w := th.Reserve("a@b.c", "1.1.1.1"); w != 0 {
		t.Fatalf("after the wait: %v", w)
	}

	// A successful attempt takes its reservation back from the ip and clears the email.
	th = newTestThrottle(t, func() time.Time { return now })
	for i := 0; i < 4; i++ {
		th.Reserve("x@y.z", "2.2.2.2")
	}
	th.Reserve("c@d.e", "2.2.2.2") // 5th on the ip, reserved
	th.Success("c@d.e", "2.2.2.2")
	if w := th.Wait("f@g.h", "2.2.2.2"); w != 0 {
		t.Errorf("ip with 4 real failures waits %v", w)
	}
}

func TestThrottleReserveConcurrent(t *testing.T) {
	th := newTestThrottle(t, time.Now)
	var wg sync.WaitGroup
	var passed atomic.Int32
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if th.Reserve("a@b.c", "1.1.1.1") == 0 {
				passed.Add(1)
			}
		}()
	}
	wg.Wait()
	if n := passed.Load(); n != 5 {
		t.Errorf("%d parallel attempts passed, want 5", n)
	}
}

func TestHashSlotsBoundConcurrency(t *testing.T) {
	var cur, peak atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			limited(func() {
				n := cur.Add(1)
				for {
					p := peak.Load()
					if n <= p || peak.CompareAndSwap(p, n) {
						break
					}
				}
				time.Sleep(5 * time.Millisecond)
				cur.Add(-1)
			})
		}()
	}
	wg.Wait()
	if p := peak.Load(); p > maxParallelHashes || p < 2 {
		t.Errorf("peak concurrency %d, want 2..%d", p, maxParallelHashes)
	}
}

func TestUserNames(t *testing.T) {
	s, _, _ := testStore(t)
	ctx := context.Background()
	named, err := s.CreateUser(ctx, "a@site.test", "Alex", goodPw, false)
	if err != nil {
		t.Fatal(err)
	}
	bare := mustUser(t, s, "b@site.test", false) // no name: left out, never replaced by the email
	got, err := s.UserNames(ctx, []int64{named.ID, bare.ID, 9999})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[named.ID] != "Alex" || got[bare.ID] != "" {
		t.Errorf("UserNames = %v", got)
	}
	if got, err := s.UserNames(ctx, nil); err != nil || len(got) != 0 {
		t.Errorf("no ids = %v, %v", got, err)
	}
}

func TestInviteCarriesLocales(t *testing.T) {
	ctx := context.Background()
	s, b, _ := testStore(t)
	owner := mustUser(t, s, "owner@b.c", true)
	if _, err := b.Exec("INSERT INTO core_sites (id, name, default_locale, theme, created_at) VALUES (7, 's', 'en', 't', '2026-01-01T00:00:00Z')"); err != nil {
		t.Fatal(err)
	}
	tok, err := s.NewInviteToken(ctx, Invite{Email: "t@b.c", SiteID: 7, RoleID: 3, CreatedBy: owner.ID, Locales: []string{"en"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.PeekInvite(ctx, tok)
	if err != nil || !reflect.DeepEqual(p.Locales, []string{"en"}) {
		t.Fatalf("peek: %v %+v", err, p)
	}
	_, got, err := s.UseInvite(ctx, tok, "T", goodPw)
	if err != nil || !reflect.DeepEqual(got.Locales, []string{"en"}) {
		t.Fatalf("use: %v %+v", err, got)
	}
	// An invite without locales reads back as nil.
	tok2, err := s.NewInviteToken(ctx, Invite{Email: "u@b.c", SiteID: 7, RoleID: 3, CreatedBy: owner.ID})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := s.PeekInvite(ctx, tok2); err != nil || p.Locales != nil {
		t.Fatalf("peek unscoped: %v %+v", err, p)
	}
}

func TestInviteBadLocalesFailsClosed(t *testing.T) {
	ctx := context.Background()
	s, b, _ := testStore(t)
	owner := mustUser(t, s, "owner@b.c", true)
	tok, err := s.NewInviteToken(ctx, Invite{Email: "t@b.c", CreatedBy: owner.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Exec("UPDATE core_tokens SET locales = 'not json'"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PeekInvite(ctx, tok); err == nil || errors.Is(err, ErrTokenInvalid) {
		t.Errorf("peek: %v; want a read error", err)
	}
	if _, _, err := s.UseInvite(ctx, tok, "T", goodPw); err == nil {
		t.Error("use: want an error")
	}
}

// A custom role already named Translator must not stop migration 00019; 00021 then removes only the default role.
func TestMigrateWithCustomTranslatorRole(t *testing.T) {
	dbtest.SQLiteOnly(t) // a data step of the SQLite migrations
	ctx := context.Background()
	b, err := db.Open(ctx, db.Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coreBefore("00019")}}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO core_roles (id, name) VALUES (50, 'Translator')",
		"INSERT INTO core_role_permissions (role_id, permission) VALUES (50, 'pages.edit')",
	} {
		if _, err := b.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
		t.Fatalf("migrate to latest: %v", err)
	}
	if v, err := migrate.Version(ctx, b, "core"); err != nil || v < 21 {
		t.Fatalf("version = %d, %v; want >= 21", v, err)
	}
	s := NewStore(b)
	custom := roleByKey(t, s, "")
	if custom.Name != "Translator (custom)" || !reflect.DeepEqual(custom.Permissions, []string{"pages.edit"}) {
		t.Errorf("custom role = %+v", custom)
	}
	roles, err := s.ListRoles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roles {
		if r.Key == "translator" {
			t.Errorf("default translator role still there: %+v", r)
		}
	}
}

// coreBefore returns the core migrations of both dialects below version prefix (e.g. "00021").
func coreBefore(prefix string) fstest.MapFS {
	old := fstest.MapFS{}
	names, _ := fs.Glob(coremig.FS, "*/*.sql")
	for _, n := range names {
		if path.Base(n) < prefix {
			data, _ := fs.ReadFile(coremig.FS, n)
			old[n] = &fstest.MapFile{Data: data}
		}
	}
	return old
}

// Migration 00021 removes the Translator role: its members and unused invites become editors with
// their languages kept, a custom "Translator (custom)" role stays, and the tasks module's tables go, if they exist.
func TestMigrateRemovesTranslator(t *testing.T) {
	dbtest.SQLiteOnly(t) // a data step of the SQLite migrations
	for _, withTasks := range []bool{true, false} {
		name := "without tasks tables"
		if withTasks {
			name = "with tasks tables"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			b, err := db.Open(ctx, db.Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { b.Close() })
			if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coreBefore("00021")}}); err != nil {
				t.Fatal(err)
			}
			s := NewStore(b)
			site := mustSite(t, s, "s")
			tr := roleByKey(t, s, "translator")
			custom, err := s.CreateRole(ctx, "Translator (custom)", []string{"pages.edit"})
			if err != nil {
				t.Fatal(err)
			}
			u, err := s.CreateUser(ctx, "tr@site.test", "Tr", goodPw, false)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetSiteMember(ctx, u.ID, site, tr.ID, []string{"en"}); err != nil {
				t.Fatal(err)
			}
			tok, err := s.NewInviteToken(ctx, Invite{Email: "new@site.test", SiteID: site, RoleID: tr.ID, CreatedBy: u.ID, Locales: []string{"en"}})
			if err != nil {
				t.Fatal(err)
			}
			if withTasks {
				for _, q := range []string{
					"CREATE TABLE tasks_tasks (id INTEGER)",
					"CREATE TABLE tasks_activity (id INTEGER)",
					"CREATE TABLE openholm_migrations_tasks (version_id INTEGER)",
					"INSERT INTO core_migration_marks (owner, version, contract) VALUES ('tasks', 1, 0)",
					// The module's other rows (what openholm module purge clears): its switch, a queued mail, its permissions.
					"INSERT INTO core_site_modules (site_id, module, enabled, updated_at) VALUES (1, 'tasks', 1, '2026-12-10T00:00:00Z')",
					"INSERT INTO core_site_modules (site_id, module, enabled, updated_at) VALUES (1, 'blog', 1, '2026-12-10T00:00:00Z')",
					"INSERT INTO core_jobs (name, status, run_at, created_at) VALUES ('tasks.mail', 'queued', '2026-12-10T00:00:00Z', '2026-12-10T00:00:00Z')",
					"INSERT INTO core_jobs (name, status, run_at, created_at) VALUES ('tasksx.other', 'queued', '2026-12-10T00:00:00Z', '2026-12-10T00:00:00Z')",
					"INSERT INTO core_permissions_seen (permission) VALUES ('tasks.manage'), ('tasks.work'), ('pages.edit')",
					"INSERT INTO core_role_permissions (role_id, permission) SELECT id, 'tasks.manage' FROM core_roles WHERE key = 'editor'",
				} {
					if _, err := b.ExecContext(ctx, q); err != nil {
						t.Fatal(err)
					}
				}
			}

			// Up to 00023: 00024 brings core_role_grants_seen back for every default role.
			if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coreBefore("00024")}}); err != nil {
				t.Fatalf("migrate to 00023: %v", err)
			}
			if v, err := migrate.Version(ctx, b, "core"); err != nil || v < 21 {
				t.Fatalf("version = %d, %v; want >= 21", v, err)
			}

			editor := roleByKey(t, s, "editor")
			roles, err := s.UserSiteRoles(ctx, u.ID)
			if err != nil || roles[site] != editor.ID {
				t.Errorf("member role = %v, %v; want editor %d", roles, err, editor.ID)
			}
			if l, err := s.SiteLocales(ctx, u.ID, site); err != nil || !reflect.DeepEqual(l, []string{"en"}) {
				t.Errorf("member locales = %v, %v; want [en]", l, err)
			}
			inv, err := s.PeekInvite(ctx, tok)
			if err != nil || inv.RoleID != editor.ID || !reflect.DeepEqual(inv.Locales, []string{"en"}) {
				t.Errorf("invite = %+v, %v; want editor %d, locales [en]", inv, err, editor.ID)
			}
			all, err := s.ListRoles(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range all {
				if r.Key == "translator" {
					t.Errorf("translator role still there: %+v", r)
				}
				if r.ID == custom.ID && (r.Name != "Translator (custom)" || !reflect.DeepEqual(r.Permissions, []string{"pages.edit"})) {
					t.Errorf("custom role = %+v", r)
				}
			}
			for _, table := range []string{"core_role_grants_seen", "tasks_tasks", "tasks_activity", "openholm_migrations_tasks"} {
				var n int
				if err := b.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&n); err != nil || n != 0 {
					t.Errorf("table %s: count %d, %v; want gone", table, n, err)
				}
			}
			var marks int
			if err := b.QueryRowContext(ctx, "SELECT count(*) FROM core_migration_marks WHERE owner = 'tasks'").Scan(&marks); err != nil || marks != 0 {
				t.Errorf("tasks marks = %d, %v; want 0", marks, err)
			}
			if withTasks {
				for q, want := range map[string]int{
					"SELECT count(*) FROM core_site_modules WHERE module = 'tasks'":                                 0,
					"SELECT count(*) FROM core_site_modules WHERE module = 'blog'":                                  1,
					"SELECT count(*) FROM core_jobs WHERE name = 'tasks.mail'":                                      0,
					"SELECT count(*) FROM core_jobs WHERE name = 'tasksx.other'":                                    1,
					"SELECT count(*) FROM core_permissions_seen WHERE permission IN ('tasks.manage', 'tasks.work')": 0,
					"SELECT count(*) FROM core_permissions_seen WHERE permission = 'pages.edit'":                    1,
					"SELECT count(*) FROM core_role_permissions WHERE permission LIKE 'tasks.%'":                    0,
				} {
					var n int
					if err := b.QueryRowContext(ctx, q).Scan(&n); err != nil || n != want {
						t.Errorf("%s = %d, %v; want %d", q, n, err, want)
					}
				}
			}
		})
	}
}

// Migration 00024 on an installation that already ran: a custom "Site owner" makes room, the default roles keep their
// grants (one the owner removed stays removed), and the new role gets on its first boot what a new installation gives it.
func TestMigrateSiteOwnerUpgrade(t *testing.T) {
	ctx := context.Background()
	b, err := db.Open(ctx, db.Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coreBefore("00024")}}); err != nil {
		t.Fatal(err)
	}
	s := NewStore(b)
	site := mustSite(t, s, "s")
	custom, err := s.CreateRole(ctx, "Site owner", []string{"pages.edit"})
	if err != nil {
		t.Fatal(err)
	}
	u := mustUser(t, s, "member@site.test", false)
	if err := s.SetSiteMember(ctx, u.ID, site, custom.ID, nil); err != nil {
		t.Fatal(err)
	}
	// What an older boot left: both permissions seen and granted to admin and editor; then the owner took
	// menus.edit from editor.
	for _, q := range []string{
		"INSERT INTO core_permissions_seen (permission) VALUES ('pages.edit'), ('menus.edit')",
		"INSERT INTO core_role_permissions (role_id, permission) SELECT id, 'pages.edit' FROM core_roles WHERE key IN ('admin', 'editor')",
		"INSERT INTO core_role_permissions (role_id, permission) SELECT id, 'menus.edit' FROM core_roles WHERE key = 'admin'",
	} {
		if _, err := b.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
		t.Fatalf("migrate to latest: %v", err)
	}
	perms := []module.Permission{
		{ID: "pages.edit", Defaults: []string{"editor", "site_owner"}},
		{ID: "menus.edit", Defaults: []string{"editor", "site_owner"}},
	}
	if err := s.SyncPermissions(ctx, perms); err != nil {
		t.Fatal(err)
	}

	roles, err := s.ListRoles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roles {
		if r.ID == custom.ID && (r.Name != "Site owner (custom)" || r.Key != "" || !reflect.DeepEqual(r.Permissions, []string{"pages.edit"}) || r.Users != 1) {
			t.Errorf("custom role = %+v", r)
		}
	}
	for key, want := range map[string][]string{
		"admin":      {"menus.edit", "pages.edit"},
		"editor":     {"pages.edit"},
		"author":     {},
		"site_owner": {"menus.edit", "pages.edit"},
	} {
		if got := roleByKey(t, s, key).Permissions; !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v; want %v", key, got, want)
		}
	}
	if r, _ := s.UserSiteRoles(ctx, u.ID); r[site] != custom.ID {
		t.Errorf("member role = %v; want the custom role %d", r, custom.ID)
	}

	fresh, _, _ := testStore(t)
	if err := fresh.SyncPermissions(ctx, perms); err != nil {
		t.Fatal(err)
	}
	if got, want := roleByKey(t, s, "site_owner").Permissions, roleByKey(t, fresh, "site_owner").Permissions; !reflect.DeepEqual(got, want) {
		t.Errorf("upgraded site owner = %v, new installation %v", got, want)
	}
}

// A default role the owner renamed Site owner also makes room: the upgrade must not stop on the unique name.
func TestMigrateSiteOwnerNameTakenByDefaultRole(t *testing.T) {
	ctx := context.Background()
	b, err := db.Open(ctx, db.Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coreBefore("00024")}}); err != nil {
		t.Fatal(err)
	}
	s := NewStore(b)
	ed := roleByKey(t, s, "editor")
	if _, err := s.UpdateRole(ctx, ed.ID, "Site owner", ed.Permissions); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
		t.Fatalf("migrate to latest: %v", err)
	}
	if got := roleByKey(t, s, "editor"); got.ID != ed.ID || got.Name != "Site owner (custom)" {
		t.Errorf("editor = %+v; want the same role named Site owner (custom)", got)
	}
	if got := roleByKey(t, s, "site_owner"); got.Name != "Site owner" {
		t.Errorf("site owner = %+v", got)
	}
}

// Peek reads a session and leaves it as it is, however long ago it was used.
func TestSessionPeek(t *testing.T) {
	ctx := context.Background()
	s, b, now := testStore(t)
	u := mustUser(t, s, "a@b.c", false)
	tok, _ := s.NewSession(ctx, u.ID, "", "")
	*now = t0.Add(5 * time.Hour)
	if got, err := s.SessionPeek(ctx, tok); err != nil || got.ID != u.ID {
		t.Fatalf("peek = %+v, %v", got, err)
	}
	var exp string
	b.QueryRow("SELECT expires_at FROM core_sessions").Scan(&exp)
	if want := t0.Add(SessionTTL).Format(timeLayout); exp != want {
		t.Errorf("expires_at = %s, want %s: a peek does not extend", exp, want)
	}
	*now = t0.Add(SessionTTL)
	if _, err := s.SessionPeek(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Errorf("expired: %v", err)
	}
}
