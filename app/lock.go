package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

const lockFile = "openholm.lock"

// errLocked means another process holds the data dir lock in an incompatible mode.
var errLocked = errors.New("data dir is locked")

// lockMode is the data dir lock a command needs.
type lockMode int

// On SQLite the lock is a file in the data dir. On Postgres there is none: the copies of Openholm share no disk, and a
// command that needs the database to itself refuses while a copy is registered as live (RunCommand).
const (
	lockNone      lockMode = iota // the command locks by itself, or needs no lock
	lockShared                    // runs alongside a server and other shared holders
	lockExclusive                 // runs alone: migrate, restore, the commands that need the data to themselves
	// lockServe is exclusive when no other process holds the lock, else shared: a second server runs beside the first
	// during our deploy. Pending migrations then need the lock exclusive, which the first server refuses.
	lockServe
)

// dataLock is a flock on <data_dir>/openholm.lock held through one open file;
// closing the file releases it. flock belongs to the open file description,
// so each dataLock excludes the others, even inside one process.
type dataLock struct {
	f    *os.File
	excl bool
}

// lockData takes the data dir lock without waiting: exclusive (excl) or shared.
// It returns errLocked when another holder is incompatible with the requested mode.
func (a *App) lockData(excl bool) (*dataLock, error) {
	path := filepath.Join(a.cfg.DataDir, lockFile)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	l := &dataLock{f: f}
	if err := l.flock(excl); err != nil {
		f.Close()
		if errors.Is(err, errLocked) {
			return nil, err
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return l, nil
}

// flock converts the lock to the mode without waiting.
func (l *dataLock) flock(excl bool) error {
	how := syscall.LOCK_SH
	if excl {
		how = syscall.LOCK_EX
	}
	if err := syscall.Flock(int(l.f.Fd()), how|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return errLocked
		}
		return err
	}
	l.excl = excl
	return nil
}

// Downgrade turns an exclusive lock into a shared one (a server, once migrated).
func (l *dataLock) Downgrade() error {
	if !l.excl {
		return nil
	}
	return l.flock(false)
}

// Upgrade turns a shared lock into an exclusive one without waiting; errLocked when
// other holders exist. flock converts by releasing first, so after a failure the
// shared lock may be gone: the caller must stop, not carry on.
func (l *dataLock) Upgrade() error {
	if l.excl {
		return nil
	}
	return l.flock(true)
}

// Close releases the lock.
func (l *dataLock) Close() { l.f.Close() }

// holdLock takes the data dir lock for the running command in mode (not lockNone).
func (a *App) holdLock(mode lockMode) error {
	l, err := a.lockData(mode != lockShared)
	if mode == lockServe && errors.Is(err, errLocked) {
		l, err = a.lockData(false)
	}
	if errors.Is(err, errLocked) {
		return fmt.Errorf("%w: %s is held by another Openholm process (a server or a restore)",
			errLocked, filepath.Join(a.cfg.DataDir, lockFile))
	}
	if err != nil {
		return err
	}
	a.lock = l
	return nil
}

// dropLock releases the command's lock.
func (a *App) dropLock() {
	if a.lock != nil {
		a.lock.Close()
		a.lock = nil
	}
}
