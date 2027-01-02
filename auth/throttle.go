package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/secrets"
)

const (
	throttleWindow = 15 * time.Minute
	throttleFree   = 4 // failures without a wait; the 5th failure starts the waits
	throttleBase   = 15 * time.Second
	throttleCap    = 5 * time.Minute
	throttleKeep   = 64 // failure times kept per key

	// throttleLock prefixes the lock of a key (db.LockKeys): a key's read-then-write steps run one after the other
	// across the copies of Openholm, and steps on other keys never wait for them.
	throttleLock = "auth.throttle:"
	// throttleTimeout bounds one throttle step on the database: the methods take no context.
	throttleTimeout = 5 * time.Second
	// throttleStamp is the time of a failure in core_throttle: UTC with nanoseconds, fixed width, so text order is time
	// order.
	throttleStamp = "2006-01-02T15:04:05.000000000Z"
	// throttleKeyName is the installation secret (core_secrets) under which emails and addresses are hashed: no row of
	// core_throttle holds one in clear text.
	throttleKeyName = "throttle.key"
)

// Throttle slows sign-in after repeated failures, per email and per IP. The failures live in the database
// (core_throttle), so every copy of Openholm on it counts them together and a restart keeps them.
//
// A step whose database read fails answers throttleBase as the wait (fails closed): a broken table never lets
// unlimited attempts through. A failed write is logged. The steps lock only their own keys, so a flood of failures on
// one address or email (its lock waits, its timeouts) slows and refuses only the attempts that share that key.
type Throttle struct {
	db     *bun.DB
	now    func() time.Time
	name   string       // keys are "<name>/<key>"; "" for the sign-in throttle
	secret *throttleKey // shared by the named throttles of one NewThrottle
}

// throttleKey is the hashing key of a throttle, read from core_secrets on first use and kept once read.
type throttleKey struct {
	mu  sync.Mutex
	key []byte
	get func(ctx context.Context) ([]byte, error)
}

// load returns the key, reading it when no read has succeeded yet: a failed read is tried again on the next call.
func (s *throttleKey) load(ctx context.Context) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key != nil {
		return s.key, nil
	}
	key, err := s.get(ctx)
	if err != nil {
		return nil, fmt.Errorf("auth: throttle: key: %w", err)
	}
	s.key = key
	return key, nil
}

// NewThrottle returns the sign-in throttle over d (core migrations applied), reading time from now. Its key is the
// secret throttle.key of d, made on first use: every copy of Openholm on d hashes alike.
func NewThrottle(d *bun.DB, now func() time.Time) *Throttle {
	return &Throttle{db: d, now: now, secret: &throttleKey{get: func(ctx context.Context) ([]byte, error) {
		return secrets.Get(ctx, d, throttleKeyName, "", secrets.NewKey)
	}}}
}

// Named returns a throttle on the same table whose counts are apart from t's and from other names': the access
// token and reset-mail throttles never slow sign-in.
func (t *Throttle) Named(name string) *Throttle {
	return &Throttle{db: t.db, now: t.now, name: name, secret: t.secret}
}

// hash is the key of core_throttle for value of kind ("e": a normalized email, "i": an address): the throttle's name,
// the kind and an HMAC of the value, so the table never holds an email or an address.
func (t *Throttle) hash(ctx context.Context, kind, value string) (string, error) {
	key, err := t.secret.load(ctx)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("auth.throttle\x00" + kind + "\x00" + value)) // apart from any other use of the key
	k := kind + ":" + hex.EncodeToString(mac.Sum(nil))
	if t.name == "" {
		return k, nil
	}
	return t.name + "/" + k, nil
}

// keys are the email's and the address's keys, in that order.
func (t *Throttle) keys(ctx context.Context, email, ip string) ([]string, error) {
	e, err := t.hash(ctx, "e", NormalizeEmail(email))
	if err != nil {
		return nil, err
	}
	i, err := t.hash(ctx, "i", ip)
	if err != nil {
		return nil, err
	}
	return []string{e, i}, nil
}

// ipKey is the address's key alone.
func (t *Throttle) ipKey(ctx context.Context, ip string) ([]string, error) {
	i, err := t.hash(ctx, "i", ip)
	if err != nil {
		return nil, err
	}
	return []string{i}, nil
}

// keysNow runs f (keys or ipKey) bounded by throttleTimeout, for the methods that take no context.
func keysNow(f func(ctx context.Context) ([]string, error)) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), throttleTimeout)
	defer cancel()
	return f(ctx)
}

// delay is the wait after n failures: nothing below 5 failures, then 15s from the 5th,
// doubling with each further failure, capped at 5 minutes.
func delay(n int) time.Duration {
	if n <= throttleFree {
		return 0
	}
	d := throttleBase
	for i := throttleFree + 1; i < n && d < throttleCap; i++ {
		d *= 2
	}
	return min(d, throttleCap)
}

// waitOf is how long key must wait at now: the delay of its failures within the window, counted from the last one.
func waitOf(ctx context.Context, conn bun.IDB, key string, now time.Time) (time.Duration, error) {
	var n int
	var last sql.NullString
	if err := conn.QueryRowContext(ctx, `SELECT count(*), MAX(at) FROM core_throttle WHERE key = ? AND at > ?`,
		key, now.Add(-throttleWindow).UTC().Format(throttleStamp)).Scan(&n, &last); err != nil {
		return 0, err
	}
	// Below the free failures nothing waits, also when another step wrote a failure stamped a moment after now.
	if delay(n) == 0 || !last.Valid {
		return 0, nil
	}
	at, err := time.Parse(throttleStamp, last.String)
	if err != nil {
		return 0, fmt.Errorf("auth: throttle time %q: %w", last.String, err)
	}
	return max(delay(n)-now.Sub(at), 0), nil
}

// waitAll is the longest wait of keys at now.
func waitAll(ctx context.Context, conn bun.IDB, keys []string, now time.Time) (time.Duration, error) {
	var wait time.Duration
	for _, k := range keys {
		w, err := waitOf(ctx, conn, k, now)
		if err != nil {
			return 0, err
		}
		wait = max(wait, w)
	}
	return wait, nil
}

// record writes a failure at now for every key (the caller holds their locks), keeps the newest throttleKeep of each
// key and drops failures older than the window: on Postgres those no other step has locked (it never waits for one).
func record(ctx context.Context, tx bun.Tx, keys []string, now time.Time) error {
	at := now.UTC().Format(throttleStamp)
	for _, k := range keys {
		if _, err := tx.ExecContext(ctx, `INSERT INTO core_throttle (key, at) VALUES (?, ?)`, k, at); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM core_throttle WHERE key = ? AND id NOT IN
			(SELECT id FROM core_throttle WHERE key = ? ORDER BY at DESC, id DESC LIMIT ?)`, k, k, throttleKeep); err != nil {
			return err
		}
	}
	old := now.Add(-throttleWindow).UTC().Format(throttleStamp)
	if db.DialectOf(tx) == db.Postgres {
		_, err := tx.ExecContext(ctx, `DELETE FROM core_throttle WHERE id IN
			(SELECT id FROM core_throttle WHERE at <= ? ORDER BY id LIMIT 1000 FOR UPDATE SKIP LOCKED)`, old)
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM core_throttle WHERE at <= ?`, old)
	return err
}

// throttleTxs is how many throttle transactions a copy of Openholm runs at once (per database handle): the most pool
// connections the throttles ever hold, however many requests wait on them.
const throttleTxs = 2

// gates are the in-memory side of the throttle's locks, per database handle (one per copy of Openholm): a step waits for
// its keys and for a transaction slot here, holding no connection, and only then begins its transaction.
var gates = struct {
	sync.Mutex
	of map[*bun.DB]*gate
}{of: map[*bun.DB]*gate{}}

// gate holds the keys in use by this copy's throttle steps and its transaction slots.
type gate struct {
	mu   sync.Mutex
	keys map[string]*keyGate // only keys a step holds or waits for: an entry goes with its last user
	txs  chan struct{}
}

// keyGate is one key's lock: a one-slot channel, so a wait can give up when its context ends.
type keyGate struct {
	ch    chan struct{}
	users int
}

func gateOf(d *bun.DB) *gate {
	gates.Lock()
	defer gates.Unlock()
	g := gates.of[d]
	if g == nil {
		g = &gate{keys: map[string]*keyGate{}, txs: make(chan struct{}, throttleTxs)}
		gates.of[d] = g
	}
	return g
}

// enter takes the keys (sorted, so two steps never wait on each other in a cycle) and then a transaction slot,
// waiting until ctx ends. The returned func gives them back; on an error nothing is held.
func (g *gate) enter(ctx context.Context, keys []string) (func(), error) {
	keys = slices.Compact(slices.Sorted(slices.Values(keys)))
	var held []string
	leave := func() {
		for _, k := range held {
			g.release(k)
		}
	}
	for _, k := range keys {
		g.mu.Lock()
		kg := g.keys[k]
		if kg == nil {
			kg = &keyGate{ch: make(chan struct{}, 1)}
			g.keys[k] = kg
		}
		kg.users++
		g.mu.Unlock()
		select {
		case kg.ch <- struct{}{}:
			held = append(held, k)
		case <-ctx.Done():
			g.drop(k)
			leave()
			return nil, ctx.Err()
		}
	}
	select {
	case g.txs <- struct{}{}:
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
	return func() {
		<-g.txs
		leave()
	}, nil
}

// release gives back key k, which the caller holds.
func (g *gate) release(k string) {
	g.mu.Lock()
	kg := g.keys[k]
	g.mu.Unlock()
	<-kg.ch
	g.drop(k)
}

// drop ends one use of key k: the entry goes with its last user.
func (g *gate) drop(k string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if kg := g.keys[k]; kg != nil {
		if kg.users--; kg.users == 0 {
			delete(g.keys, k)
		}
	}
}

// locked runs f in a transaction holding the locks of keys: first this copy's gate (in memory: the keys, then one
// of throttleTxs transaction slots), then the database's locks of the keys, which order the copies. A step that cannot
// get them within throttleTimeout fails.
func (t *Throttle) locked(keys []string, f func(ctx context.Context, tx bun.Tx) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), throttleTimeout)
	defer cancel()
	leave, err := gateOf(t.db).enter(ctx, keys)
	if err != nil {
		return fmt.Errorf("auth: throttle: wait for a step on the same keys: %w", err)
	}
	defer leave()
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = throttleLock + k
	}
	return t.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := db.LockKeys(ctx, tx, names...); err != nil {
			return err
		}
		return f(ctx, tx)
	})
}

// read answers wait from the keys; an error (of the keys or the database) is logged and answers throttleBase.
func (t *Throttle) read(keys []string, err error) time.Duration {
	if err != nil {
		slog.Error("auth: throttle: read failed; refusing the attempt", "throttle", t.name, "err", err)
		return throttleBase
	}
	ctx, cancel := context.WithTimeout(context.Background(), throttleTimeout)
	defer cancel()
	wait, err := waitAll(ctx, t.db, keys, t.now())
	if err != nil {
		slog.Error("auth: throttle: read failed; refusing the attempt", "throttle", t.name, "err", err)
		return throttleBase
	}
	return wait
}

func (t *Throttle) logWrite(err error) {
	if err != nil {
		slog.Error("auth: throttle: write failed", "throttle", t.name, "err", err)
	}
}

// Wait returns how long a sign-in for email from ip must wait; 0 means go ahead.
func (t *Throttle) Wait(email, ip string) time.Duration {
	return t.read(t.emailIP(email, ip))
}

// emailIP is keys bounded by throttleTimeout.
func (t *Throttle) emailIP(email, ip string) ([]string, error) {
	return keysNow(func(ctx context.Context) ([]string, error) { return t.keys(ctx, email, ip) })
}

// ipNow is ipKey bounded by throttleTimeout.
func (t *Throttle) ipNow(ip string) ([]string, error) {
	return keysNow(func(ctx context.Context) ([]string, error) { return t.ipKey(ctx, ip) })
}

// Reserve is Wait and Fail in one locked step, so parallel attempts, on this copy or another, cannot all pass the
// check before any failure is recorded. When the caller must wait it returns the wait and records nothing. Otherwise
// it records the attempt as a failure and returns 0; a successful attempt takes that back with Success.
func (t *Throttle) Reserve(email, ip string) time.Duration {
	keys, err := t.emailIP(email, ip)
	// A caller that must wait already is answered without a lock or a transaction: a flood of attempts on one key
	// never queues up for the step. A key that cannot be read answers throttleBase here.
	if wait := t.read(keys, err); wait > 0 {
		return wait
	}
	var wait time.Duration
	err = t.locked(keys, func(ctx context.Context, tx bun.Tx) error {
		now := t.now()
		var err error
		if wait, err = waitAll(ctx, tx, keys, now); err != nil || wait > 0 {
			return err
		}
		return record(ctx, tx, keys, now)
	})
	if err != nil {
		slog.Error("auth: throttle: reserve failed; refusing the attempt", "throttle", t.name, "err", err)
		return throttleBase
	}
	return wait
}

// Fail records a failed sign-in against the email and the IP.
func (t *Throttle) Fail(email, ip string) {
	keys, err := t.emailIP(email, ip)
	if err != nil {
		t.logWrite(err)
		return
	}
	t.logWrite(t.locked(keys, func(ctx context.Context, tx bun.Tx) error {
		return record(ctx, tx, keys, t.now())
	}))
}

// WaitIP is Wait for the IP key alone: how long ip must wait; 0 means go ahead.
func (t *Throttle) WaitIP(ip string) time.Duration {
	return t.read(t.ipNow(ip))
}

// Prune deletes the failures of every key (every named throttle) older than the window: they count for nothing, and a
// failure written later drops them too, but only when one comes. The job core.throttle_prune runs it every 15 minutes,
// so no row outlives its window by more than that (nor sits in the daily backups); the keys are HMACs, never an email
// or an address.
func (t *Throttle) Prune(ctx context.Context) error {
	old := t.now().Add(-throttleWindow).UTC().Format(throttleStamp)
	if _, err := t.db.ExecContext(ctx, `DELETE FROM core_throttle WHERE at <= ?`, old); err != nil {
		return fmt.Errorf("auth: throttle: prune: %w", err)
	}
	return nil
}

// CheckIP is WaitIP that returns a database error instead of answering it as a wait, for a caller that tells the
// client the service is unavailable rather than that its credentials are wrong.
func (t *Throttle) CheckIP(ip string) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(context.Background(), throttleTimeout)
	defer cancel()
	keys, err := t.ipKey(ctx, ip)
	if err != nil {
		return 0, err
	}
	wait, err := waitAll(ctx, t.db, keys, t.now())
	if err != nil {
		return 0, fmt.Errorf("auth: throttle: read: %w", err)
	}
	return wait, nil
}

// FailIP records a failure against the IP alone, for callers that have no email.
func (t *Throttle) FailIP(ip string) {
	keys, err := t.ipNow(ip)
	if err != nil {
		t.logWrite(err)
		return
	}
	t.logWrite(t.locked(keys, func(ctx context.Context, tx bun.Tx) error {
		return record(ctx, tx, keys, t.now())
	}))
}

// Success forgets the email's failures and takes back the failure Reserve recorded
// for this attempt on the IP; the IP keeps the count of its real failures.
func (t *Throttle) Success(email, ip string) {
	keys, err := t.emailIP(email, ip)
	if err != nil {
		t.logWrite(err)
		return
	}
	t.logWrite(t.locked(keys, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM core_throttle WHERE key = ?`, keys[0]); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM core_throttle WHERE id =
			(SELECT id FROM core_throttle WHERE key = ? ORDER BY at DESC, id DESC LIMIT 1)`, keys[1])
		return err
	}))
}

// Cooldown enforces a minimum wait between actions on key across restarts and copies. When key was used within
// window, it returns the remaining wait and records nothing; otherwise it records the use and returns 0.
// window should not exceed throttleWindow so Prune never drops an active cooldown.
func (t *Throttle) Cooldown(ctx context.Context, key string, window time.Duration) (time.Duration, error) {
	k, err := t.hash(ctx, "c", key)
	if err != nil {
		return 0, err
	}
	var wait time.Duration
	err = t.locked([]string{k}, func(ctx context.Context, tx bun.Tx) error {
		now := t.now()
		var last sql.NullString
		cutoff := now.Add(-window).UTC().Format(throttleStamp)
		if err := tx.QueryRowContext(ctx, `SELECT MAX(at) FROM core_throttle WHERE key = ? AND at > ?`, k, cutoff).Scan(&last); err != nil {
			return err
		}
		if last.Valid {
			at, err := time.Parse(throttleStamp, last.String)
			if err != nil {
				return fmt.Errorf("auth: throttle time %q: %w", last.String, err)
			}
			if rem := window - now.Sub(at); rem > 0 {
				wait = rem
				return nil
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM core_throttle WHERE key = ?`, k); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO core_throttle (key, at) VALUES (?, ?)`, k, now.UTC().Format(throttleStamp))
		return err
	})
	if err != nil {
		return 0, err
	}
	return wait, nil
}

// ClearCooldown forgets any active cooldown for key (for example when the guarded send failed).
func (t *Throttle) ClearCooldown(ctx context.Context, key string) {
	k, err := t.hash(ctx, "c", key)
	if err != nil {
		t.logWrite(err)
		return
	}
	t.logWrite(t.locked([]string{k}, func(ctx context.Context, tx bun.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM core_throttle WHERE key = ?`, k)
		return err
	}))
}
