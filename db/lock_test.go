package db

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/uptrace/bun"
)

// lockDBs opens two handles on one database (two copies of Openholm) with the core_locks table of migration 00020: one
// SQLite file, or one Postgres schema under make test-pg.
func lockDBs(t *testing.T) (*bun.DB, *bun.DB) {
	t.Helper()
	ctx := context.Background()
	p := filepath.Join(t.TempDir(), "openholm.db")
	var out [2]*bun.DB
	for i := range out {
		d, err := Open(ctx, Options{Path: p})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		out[i] = d
	}
	ddl := `CREATE TABLE core_locks (name TEXT PRIMARY KEY)`
	if DialectOf(out[0]) == Postgres {
		ddl = `CREATE TABLE core_locks (name TEXT COLLATE "C" PRIMARY KEY)`
	}
	if _, err := out[0].ExecContext(ctx, ddl); err != nil {
		t.Fatal(err)
	}
	return out[0], out[1]
}

// lockIn begins a transaction on d and takes the lock name in it; the result comes on the channel.
func lockIn(ctx context.Context, d *bun.DB, name string) (chan error, *bun.Tx) {
	done := make(chan error, 1)
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		done <- err
		return done, nil
	}
	go func() { done <- Lock(ctx, tx, name) }()
	return done, &tx
}

// A transaction locking a name another transaction holds waits until that one commits.
func TestLockSerializesTwoTx(t *testing.T) {
	ctx := context.Background()
	a, b := lockDBs(t)
	tx1, err := a.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx1.Rollback()
	if err := Lock(ctx, tx1, "test.tree:1"); err != nil {
		t.Fatal(err)
	}
	done, tx2 := lockIn(ctx, b, "test.tree:1")
	if tx2 == nil {
		t.Fatal(<-done)
	}
	defer tx2.Rollback()
	select {
	case err := <-done:
		t.Fatalf("second Lock returned (%v) while the first transaction holds the lock", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx1.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("second Lock after the commit: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("second Lock still waits after the first transaction committed")
	}
	// A rollback ends the lock too.
	if err := tx2.Rollback(); err != nil {
		t.Fatal(err)
	}
	tx3, err := a.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx3.Rollback()
	if err := Lock(ctx, tx3, "test.tree:1"); err != nil {
		t.Fatalf("Lock after a rollback: %v", err)
	}
}

// On Postgres a lock is the row of its name: another name does not wait.
func TestLockOtherNameDoesNotWait(t *testing.T) {
	ctx := context.Background()
	a, b := lockDBs(t)
	if DialectOf(a) != Postgres {
		t.Skip("Postgres only: SQLite has one writer")
	}
	tx1, err := a.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx1.Rollback()
	if err := Lock(ctx, tx1, "test.tree:1"); err != nil {
		t.Fatal(err)
	}
	done, tx2 := lockIn(ctx, b, "test.tree:2")
	if tx2 == nil {
		t.Fatal(<-done)
	}
	defer tx2.Rollback()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("a lock of another name waits")
	}
}

// Hold on Postgres runs the work of two copies one after the other; on SQLite it runs f at once, and f may use the
// handle's one connection.
func TestHold(t *testing.T) {
	ctx := context.Background()
	a, b := lockDBs(t)
	if DialectOf(a) != Postgres {
		var n int
		err := Hold(ctx, a, "test.index:1", func() error {
			return a.QueryRowContext(ctx, `SELECT count(*) FROM core_locks`).Scan(&n)
		})
		if err != nil {
			t.Fatalf("Hold on SQLite: %v", err)
		}
		return
	}
	inA, release := make(chan struct{}), make(chan struct{})
	aDone := make(chan error, 1)
	go func() {
		aDone <- Hold(ctx, a, "test.index:1", func() error {
			close(inA)
			<-release
			// f uses the pool beside the lock's transaction.
			var n int
			return a.QueryRowContext(ctx, `SELECT count(*) FROM core_locks`).Scan(&n)
		})
	}()
	<-inA
	inB := make(chan struct{})
	bDone := make(chan error, 1)
	go func() { bDone <- Hold(ctx, b, "test.index:1", func() error { close(inB); return nil }) }()
	select {
	case <-inB:
		t.Fatal("the second Hold ran while the first holds the lock")
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := <-aDone; err != nil {
		t.Fatal(err)
	}
	select {
	case <-inB:
	case <-time.After(4 * time.Second):
		t.Fatal("the second Hold still waits after the first ended")
	}
	if err := <-bDone; err != nil {
		t.Fatal(err)
	}
}

// A panic in f ends Hold's lock: a later Hold of the name, on another copy, runs.
func TestHoldReleasesOnPanic(t *testing.T) {
	ctx := context.Background()
	a, b := lockDBs(t)
	func() {
		defer func() {
			if p := recover(); p != "boom" {
				t.Fatalf("recovered %v, want the panic of f", p)
			}
		}()
		Hold(ctx, a, "test.index:1", func() error { panic("boom") })
	}()
	done := make(chan error, 1)
	go func() { done <- Hold(ctx, b, "test.index:1", func() error { return nil }) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("the lock is still held after f panicked")
	}
}

// LockKeys: a transaction locking a name another holds waits until that one ends; other names do not wait (Postgres;
// SQLite has one writer). No row is left in core_locks for the names.
func TestLockKeys(t *testing.T) {
	ctx := context.Background()
	a, b := lockDBs(t)
	tx1, err := a.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx1.Rollback()
	if err := LockKeys(ctx, tx1, "test.k:b", "test.k:a", "test.k:a"); err != nil {
		t.Fatal(err)
	}
	if DialectOf(a) != Postgres {
		return
	}
	lockKeysIn := func(names ...string) (chan error, bun.Tx) {
		done := make(chan error, 1)
		tx, err := b.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		go func() { done <- LockKeys(ctx, tx, names...) }()
		return done, tx
	}
	other, txo := lockKeysIn("test.k:c", "test.k:d")
	defer txo.Rollback()
	select {
	case err := <-other:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("other names wait")
	}
	txo.Rollback()
	same, txs := lockKeysIn("test.k:z", "test.k:a")
	defer txs.Rollback()
	select {
	case err := <-same:
		t.Fatalf("LockKeys of a held name returned (%v)", err)
	case <-time.After(300 * time.Millisecond):
	}
	tx1.Rollback()
	select {
	case err := <-same:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("LockKeys still waits after the holder ended")
	}
	var n int
	if err := a.QueryRowContext(ctx, `SELECT count(*) FROM core_locks`).Scan(&n); err != nil || n != 0 {
		t.Errorf("core_locks rows = %d, %v; want none", n, err)
	}
}
