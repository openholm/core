package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/db/dbtest"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
)

// throttleDB opens the migrated database at path: two calls on one path are two copies of Openholm on one database.
func throttleDB(t *testing.T, path string) *bun.DB {
	t.Helper()
	ctx := context.Background()
	b, err := db.Open(ctx, db.Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
		t.Fatal(err)
	}
	return b
}

// newTestThrottle is a throttle over a migrated temp database, reading time from now.
func newTestThrottle(t *testing.T, now func() time.Time) *Throttle {
	t.Helper()
	return NewThrottle(throttleDB(t, filepath.Join(t.TempDir(), "openholm.db")), now)
}

func throttleRows(t *testing.T, b *bun.DB, key string) int {
	t.Helper()
	var n int
	if err := b.QueryRowContext(context.Background(), `SELECT count(*) FROM core_throttle WHERE key = ?`, key).
		Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Two copies on one database count the failures together: the limits do not grow with the number of copies.
func TestThrottleSharedByTwoCopies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "openholm.db")
	now := t0
	clock := func() time.Time { return now }
	a, b := NewThrottle(throttleDB(t, path), clock), NewThrottle(throttleDB(t, path), clock)
	for i := range 4 {
		th := a
		if i%2 == 1 {
			th = b
		}
		th.Fail("a@b.c", "1.1.1.1")
	}
	if w := a.Wait("a@b.c", "9.9.9.9"); w != 0 {
		t.Fatalf("4 failures over two copies: wait %v", w)
	}
	b.Fail("a@b.c", "1.1.1.1") // the 5th, on B
	for name, th := range map[string]*Throttle{"A": a, "B": b} {
		if w := th.Wait("a@b.c", "9.9.9.9"); w != 15*time.Second {
			t.Errorf("copy %s: email wait %v, want 15s", name, w)
		}
		if w := th.WaitIP("1.1.1.1"); w != 15*time.Second {
			t.Errorf("copy %s: ip wait %v, want 15s", name, w)
		}
	}
	// A success on A clears the email for B too.
	a.Success("a@b.c", "2.2.2.2")
	if w := b.Wait("a@b.c", "9.9.9.9"); w != 0 {
		t.Errorf("email after success on the other copy: %v", w)
	}

	// Parallel attempts on both copies: five pass in all, not five per copy.
	var wg sync.WaitGroup
	var passed atomic.Int32
	for i := range 40 {
		th := a
		if i%2 == 1 {
			th = b
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if th.Reserve("x@y.z", "3.3.3.3") == 0 {
				passed.Add(1)
			}
		}()
	}
	wg.Wait()
	if n := passed.Load(); n != 5 {
		t.Errorf("%d parallel attempts passed on two copies, want 5", n)
	}
}

// A flood of failures on one address locks only that address's key: while steps on it are slow and
// queue up on both copies, a sign-in from another email and address goes through at once. The attacked address
// still gets its waits on both copies.
func TestThrottleFloodLocksOnlyItsKey(t *testing.T) {
	quiet(t)
	path := filepath.Join(t.TempDir(), "openholm.db")
	now := t0
	clock := func() time.Time { return now }
	da, dbB := throttleDB(t, path), throttleDB(t, path)
	if db.DialectOf(da) != db.Postgres {
		t.Skip("Postgres only: SQLite has one writer")
	}
	a, b := NewThrottle(da, clock), NewThrottle(dbB, clock)
	for range 5 {
		b.FailIP("6.6.6.6")
	}
	// From now on every failure written for the attacked address takes a second, holding its step's locks.
	dbtest.Trigger(t, da, "slow_flood", "BEFORE INSERT ON core_throttle", "SELECT 1",
		"IF NEW.key = 'i:6.6.6.6' THEN PERFORM pg_sleep(1); END IF")
	var wg sync.WaitGroup
	for i := range 4 {
		th := a
		if i%2 == 1 {
			th = b
		}
		wg.Add(1)
		go func() { defer wg.Done(); th.Fail("x@y.z", "6.6.6.6") }()
	}
	time.Sleep(200 * time.Millisecond) // the flood holds the address's lock
	start := time.Now()
	if w := a.Reserve("ok@example.test", "7.7.7.7"); w != 0 {
		t.Errorf("sign-in from another address: wait %v", w)
	}
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Errorf("sign-in from another address took %v behind the flood", took)
	}
	wg.Wait()
	for name, th := range map[string]*Throttle{"A": a, "B": b} {
		if w := th.WaitIP("6.6.6.6"); w < 15*time.Second {
			t.Errorf("copy %s: attacked address waits %v, want at least 15s", name, w)
		}
	}
}

// More concurrent attempts on one address than a copy has pool connections wait in memory, not on
// connections: a sign-in from another email and address, and other work on the database, still go through at once
// on both copies, and the attacked address gets its wait on both.
func TestThrottleFloodOffThePool(t *testing.T) {
	quiet(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "openholm.db")
	now := t0
	clock := func() time.Time { return now }
	da, dbB := throttleDB(t, path), throttleDB(t, path)
	if db.DialectOf(da) != db.Postgres {
		t.Skip("Postgres only: SQLite has one connection and one writer")
	}
	a, b := NewThrottle(da, clock), NewThrottle(dbB, clock)
	// Every failure written for the attacked address takes 300 ms, holding its step.
	dbtest.Trigger(t, da, "slow_flood", "BEFORE INSERT ON core_throttle", "SELECT 1",
		"IF NEW.key = 'i:6.6.6.6' THEN PERFORM pg_sleep(0.3); END IF")
	var wg sync.WaitGroup
	for i := range 40 { // 20 per copy, on pools of 4
		th := a
		if i%2 == 1 {
			th = b
		}
		wg.Add(1)
		go func() { defer wg.Done(); th.Reserve(fmt.Sprintf("x%d@y.z", i), "6.6.6.6") }()
	}
	time.Sleep(200 * time.Millisecond) // the flood is on
	for name, c := range map[string]struct {
		th *Throttle
		d  *bun.DB
	}{"A": {a, da}, "B": {b, dbB}} {
		start := time.Now()
		if w := c.th.Reserve("ok"+name+"@example.test", "7.7.7."+name); w != 0 {
			t.Errorf("copy %s: sign-in from another address: wait %v", name, w)
		}
		var one int
		if err := c.d.QueryRowContext(ctx, `SELECT 1`).Scan(&one); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > time.Second {
			t.Errorf("copy %s: sign-in and a query took %v during the flood", name, took)
		}
	}
	wg.Wait()
	for name, th := range map[string]*Throttle{"A": a, "B": b} {
		if w := th.WaitIP("6.6.6.6"); w < 15*time.Second {
			t.Errorf("copy %s: attacked address waits %v, want at least 15s", name, w)
		}
	}
	if n := len(gateOf(da).keys) + len(gateOf(dbB).keys); n != 0 {
		t.Errorf("%d key gates left after the flood", n)
	}
}

// Named throttles share the table but not the counts.
func TestThrottleNamedApart(t *testing.T) {
	now := t0
	th := newTestThrottle(t, func() time.Time { return now })
	token := th.Named("token")
	for range 5 {
		token.FailIP("1.1.1.1")
	}
	if w := token.WaitIP("1.1.1.1"); w != 15*time.Second {
		t.Errorf("token throttle: %v", w)
	}
	if w := th.WaitIP("1.1.1.1"); w != 0 {
		t.Errorf("sign-in throttle counts the token failures: %v", w)
	}
}

// Failures older than the window go when a failure is written, and a key keeps at most throttleKeep of them.
func TestThrottlePrunesOnWrite(t *testing.T) {
	now := t0
	b := throttleDB(t, filepath.Join(t.TempDir(), "openholm.db"))
	th := NewThrottle(b, func() time.Time { return now })
	for range throttleKeep + 6 {
		th.FailIP("1.1.1.1")
	}
	if n := throttleRows(t, b, rowKey(t, th, "i", "1.1.1.1")); n != throttleKeep {
		t.Errorf("rows of a key = %d, want %d", n, throttleKeep)
	}
	now = now.Add(throttleWindow)
	th.FailIP("2.2.2.2")
	if n := throttleRows(t, b, rowKey(t, th, "i", "1.1.1.1")); n != 0 {
		t.Errorf("rows past the window = %d, want 0", n)
	}
}

// A throttle whose database fails answers a wait: sign-in is refused rather than left unthrottled.
func TestThrottleFailsClosed(t *testing.T) {
	quiet(t)
	b := throttleDB(t, filepath.Join(t.TempDir(), "openholm.db"))
	th := NewThrottle(b, func() time.Time { return t0 })
	if _, err := b.ExecContext(context.Background(), `DROP TABLE core_throttle`); err != nil {
		t.Fatal(err)
	}
	if w := th.Reserve("a@b.c", "1.1.1.1"); w <= 0 {
		t.Errorf("Reserve on a failing database: %v, want a wait", w)
	}
	if w := th.Wait("a@b.c", "1.1.1.1"); w <= 0 {
		t.Errorf("Wait on a failing database: %v, want a wait", w)
	}
	if w := th.WaitIP("1.1.1.1"); w <= 0 {
		t.Errorf("WaitIP on a failing database: %v, want a wait", w)
	}
	th.Fail("a@b.c", "1.1.1.1") // logged, no panic
	th.Success("a@b.c", "1.1.1.1")
}

// quiet sends the logs to nowhere for the test's lifetime.
func quiet(t *testing.T) {
	t.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
}

// Prune forgets the failures older than the window, of every named throttle, and keeps the newer ones.
func TestThrottlePrune(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	th := newTestThrottle(t, func() time.Time { return now })
	token := th.Named("token")
	th.Fail("a@example.test", "1.1.1.1")
	token.FailIP("2.2.2.2")
	now = now.Add(throttleWindow - time.Minute)
	th.Fail("b@example.test", "3.3.3.3")
	now = now.Add(2 * time.Minute) // the first two failures are past the window, the last is not
	if err := th.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	var keys []string
	if err := th.db.NewRaw(`SELECT key FROM core_throttle ORDER BY key`).Scan(ctx, &keys); err != nil {
		t.Fatal(err)
	}
	want := []string{rowKey(t, th, "e", "b@example.test"), rowKey(t, th, "i", "3.3.3.3")}
	slices.Sort(want)
	if fmt.Sprint(keys) != fmt.Sprint(want) {
		t.Errorf("rows left = %v, want %v", keys, want)
	}
}

// rowKey is the key of core_throttle that th writes for value of kind ("e" or "i").
func rowKey(t *testing.T, th *Throttle, kind, value string) string {
	t.Helper()
	k, err := th.hash(context.Background(), kind, value)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func countRows(t *testing.T, b *bun.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := b.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// No email or IP is stored in clear text; one email in any case and spacing is one key.
func TestThrottleNoClearText(t *testing.T) {
	b := throttleDB(t, filepath.Join(t.TempDir(), "openholm.db"))
	th := NewThrottle(b, func() time.Time { return t0 })
	th.Fail(" A@Example.test", "10.1.2.3")
	th.Named("token").FailIP("10.1.2.3")
	if n := countRows(t, b, `SELECT count(*) FROM core_throttle WHERE lower(key) LIKE '%example%' OR key LIKE '%10.1.2.3%'`); n != 0 {
		t.Errorf("%d rows hold an email or IP in clear text", n)
	}
	if n := countRows(t, b, `SELECT count(*) FROM core_locks WHERE lower(name) LIKE '%example%' OR name LIKE '%10.1.2.3%'`); n != 0 {
		t.Errorf("%d locks name an email or IP in clear text", n)
	}
	if n := throttleRows(t, b, rowKey(t, th, "e", "a@example.test")); n != 1 {
		t.Errorf("rows of the normalized email = %d, want 1", n)
	}
	var keys []string
	if err := b.NewRaw(`SELECT key FROM core_throttle`).Scan(context.Background(), &keys); err != nil {
		t.Fatal(err)
	}
	shape := regexp.MustCompile(`^(token/)?[ei]:[0-9a-f]{64}$`)
	if len(keys) != 3 {
		t.Errorf("keys = %v, want 3", keys)
	}
	for _, k := range keys {
		if !shape.MatchString(k) {
			t.Errorf("key %q is not a hashed key", k)
		}
	}
}

// A throttle whose key cannot be read refuses like one whose database fails, and writes nothing.
func TestThrottleKeyFailsClosed(t *testing.T) {
	quiet(t)
	b := throttleDB(t, filepath.Join(t.TempDir(), "openholm.db"))
	th := NewThrottle(b, func() time.Time { return t0 })
	th.secret.get = func(context.Context) ([]byte, error) { return nil, errors.New("no key") }
	if w := th.Reserve("a@b.c", "1.1.1.1"); w <= 0 {
		t.Errorf("Reserve without a key: %v, want a wait", w)
	}
	if w := th.Wait("a@b.c", "1.1.1.1"); w <= 0 {
		t.Errorf("Wait without a key: %v, want a wait", w)
	}
	if w := th.WaitIP("1.1.1.1"); w <= 0 {
		t.Errorf("WaitIP without a key: %v, want a wait", w)
	}
	if _, err := th.CheckIP("1.1.1.1"); err == nil {
		t.Error("CheckIP without a key: no error")
	}
	th.Fail("a@b.c", "1.1.1.1")
	th.FailIP("1.1.1.1")
	th.Success("a@b.c", "1.1.1.1")
	if n := countRows(t, b, `SELECT count(*) FROM core_throttle`); n != 0 {
		t.Errorf("rows written without a key = %d, want 0", n)
	}
}

// The key is read once and cached, also for named throttles; a failed read is tried again on the next call.
func TestThrottleKeyCached(t *testing.T) {
	b := throttleDB(t, filepath.Join(t.TempDir(), "openholm.db"))
	th := NewThrottle(b, func() time.Time { return t0 })
	var calls atomic.Int32
	th.secret.get = func(context.Context) ([]byte, error) {
		if calls.Add(1) == 1 {
			return nil, errors.New("not yet")
		}
		return make([]byte, 32), nil
	}
	quiet(t)
	for range 3 {
		th.Wait("a@b.c", "1.1.1.1")
	}
	th.Named("token").WaitIP("1.1.1.1")
	if n := calls.Load(); n != 2 {
		t.Errorf("key reads = %d, want 2 (one failed, one cached)", n)
	}
}

func TestThrottleCooldown(t *testing.T) {
	now := t0
	th := newTestThrottle(t, func() time.Time { return now }).Named("ready")
	ctx := context.Background()
	const window = 5 * time.Minute

	if w, err := th.Cooldown(ctx, "1:pages:e1", window); err != nil || w != 0 {
		t.Fatalf("first Cooldown = %v, %v; want 0, nil", w, err)
	}
	// Another key is unaffected.
	if w, err := th.Cooldown(ctx, "1:pages:e2", window); err != nil || w != 0 {
		t.Fatalf("other key Cooldown = %v, %v; want 0, nil", w, err)
	}
	// Repeat after 1 minute waits 4 minutes.
	now = now.Add(time.Minute)
	if w, err := th.Cooldown(ctx, "1:pages:e1", window); err != nil || w != 4*time.Minute {
		t.Fatalf("repeat Cooldown = %v, %v; want 4m, nil", w, err)
	}
	// ClearCooldown allows immediate retry.
	th.ClearCooldown(ctx, "1:pages:e1")
	if w, err := th.Cooldown(ctx, "1:pages:e1", window); err != nil || w != 0 {
		t.Fatalf("after ClearCooldown = %v, %v; want 0, nil", w, err)
	}
	// After window expires, allowed again.
	now = now.Add(window + time.Second)
	if w, err := th.Cooldown(ctx, "1:pages:e1", window); err != nil || w != 0 {
		t.Fatalf("after expiry Cooldown = %v, %v; want 0, nil", w, err)
	}
}
