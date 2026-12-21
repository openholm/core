package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
)

const timeLayout = "2006-01-02T15:04:05Z"

// User is an account.
type User struct {
	ID                       int64
	Email, Name              string
	IsOwner                  bool
	DisabledAt, LastActiveAt *time.Time
	CreatedAt                time.Time
}

// Store persists users, sessions and one-time links.
type Store struct {
	db  *bun.DB
	now func() time.Time

	mu         sync.RWMutex
	registered []string // permission ids from the last SyncPermissions, sorted
}

// NewStore returns a Store over db (core migrations must be applied).
func NewStore(db *bun.DB) *Store { return &Store{db: db, now: time.Now} }

// DB is the database of the store; nil for a nil store.
func (s *Store) DB() *bun.DB {
	if s == nil {
		return nil
	}
	return s.db
}

func (s *Store) stamp() string { return s.now().UTC().Format(timeLayout) }

const userCols = "id, email, name, is_owner, disabled_at, created_at, last_active_at"

type rowScanner interface{ Scan(dest ...any) error }

// scanUser reads the userCols columns.
func scanUser(r rowScanner) (User, error) {
	var u User
	var disabled, created, active sql.NullString
	if err := r.Scan(&u.ID, &u.Email, &u.Name, &u.IsOwner, &disabled, &created, &active); err != nil {
		return User{}, err
	}
	u.CreatedAt = parseTime(created.String)
	if disabled.Valid {
		t := parseTime(disabled.String)
		u.DisabledAt = &t
	}
	if active.Valid {
		t := parseTime(active.String)
		u.LastActiveAt = &t
	}
	return u, nil
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(timeLayout, s)
	return t
}

// execer is the part of *bun.DB and bun.Tx that inserts a user.
type execer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// insertUser stores a user whose password was checked and hashed already.
func (s *Store) insertUser(ctx context.Context, x execer, email, name, hash string, owner bool) (User, error) {
	email = NormalizeEmail(email)
	if email == "" {
		return User{}, errors.New("auth: email is required")
	}
	name = strings.TrimSpace(name)
	var id int64
	err := x.QueryRowContext(ctx,
		"INSERT INTO core_users (email, name, password_hash, is_owner, created_at) VALUES (?, ?, ?, ?, ?) RETURNING id",
		email, name, hash, owner, s.stamp()).Scan(&id)
	if err != nil {
		if db.IsUnique(err, "email") {
			return User{}, ErrEmailTaken
		}
		return User{}, fmt.Errorf("auth: create user: %w", err)
	}
	return User{ID: id, Email: email, Name: name, IsOwner: owner, CreatedAt: s.now().UTC().Truncate(time.Second)}, nil
}

// CreateUser adds an account; the email is normalized and must be unused.
func (s *Store) CreateUser(ctx context.Context, email, name, pw string, owner bool) (User, error) {
	if err := CheckPasswordRules(pw); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(pw)
	if err != nil {
		return User{}, err
	}
	return s.insertUser(ctx, s.db, email, name, hash, owner)
}

// UserByID returns ErrNotFound for an unknown id.
func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	return s.one(ctx, "SELECT "+userCols+" FROM core_users WHERE id = ?", id)
}

// UserByEmail returns ErrNotFound for an unknown email.
func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	return s.one(ctx, "SELECT "+userCols+" FROM core_users WHERE email = ?", NormalizeEmail(email))
}

func (s *Store) one(ctx context.Context, q string, args ...any) (User, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, q, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("auth: read user: %w", err)
	}
	return u, nil
}

// UserNames returns the display name of each given account in one query. Accounts with no name
// and unknown ids are left out: an email is never a fallback, because the caller may show the
// result to people who are not allowed to see addresses.
func (s *Store) UserNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, name FROM core_users WHERE id IN (?)", bun.In(ids))
	if err != nil {
		return nil, fmt.Errorf("auth: user names: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("auth: user names: %w", err)
		}
		if strings.TrimSpace(name) != "" {
			out[id] = name
		}
	}
	return out, rows.Err()
}

// ListUsers returns every account, oldest first.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+userCols+" FROM core_users ORDER BY id")
	if err != nil {
		return nil, fmt.Errorf("auth: list users: %w", err)
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("auth: list users: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// CountUsers returns the number of accounts.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM core_users").Scan(&n); err != nil {
		return 0, fmt.Errorf("auth: count users: %w", err)
	}
	return n, nil
}

// affected turns "no row changed" into ErrNotFound.
func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetName changes the display name.
func (s *Store) SetName(ctx context.Context, id int64, name string) error {
	return affected(s.db.ExecContext(ctx, "UPDATE core_users SET name = ? WHERE id = ?", strings.TrimSpace(name), id))
}

// SetPassword replaces the password, revokes every session of the user and drops its reset links.
func (s *Store) SetPassword(ctx context.Context, id int64, pw string) error {
	if err := CheckPasswordRules(pw); err != nil {
		return err
	}
	hash, err := HashPassword(pw)
	if err != nil {
		return err
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		return setPassword(ctx, tx, id, hash)
	})
}

// ChangePassword replaces the password and revokes every session of the user except
// the one with id keepID (a session id from Session).
func (s *Store) ChangePassword(ctx context.Context, id int64, pw, keepID string) error {
	if err := CheckPasswordRules(pw); err != nil {
		return err
	}
	hash, err := HashPassword(pw)
	if err != nil {
		return err
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := affected(tx.ExecContext(ctx, "UPDATE core_users SET password_hash = ? WHERE id = ?", hash, id)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM core_sessions WHERE user_id = ? AND id <> ?", id, keepID); err != nil {
			return err
		}
		return dropResetLinks(ctx, tx, id)
	})
}

func setPassword(ctx context.Context, tx bun.Tx, id int64, hash string) error {
	if err := affected(tx.ExecContext(ctx, "UPDATE core_users SET password_hash = ? WHERE id = ?", hash, id)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM core_sessions WHERE user_id = ?", id); err != nil {
		return err
	}
	return dropResetLinks(ctx, tx, id)
}

// dropResetLinks deletes the user's outstanding reset links: a password change makes them stale.
func dropResetLinks(ctx context.Context, tx bun.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM core_tokens WHERE user_id = ? AND purpose = 'reset'", id)
	return err
}

// otherOwners counts enabled owners besides id.
func otherOwners(ctx context.Context, tx bun.Tx, id int64) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx,
		"SELECT count(*) FROM core_users WHERE is_owner = TRUE AND disabled_at IS NULL AND id <> ?", id).Scan(&n)
	return n, err
}

// SetOwner grants or clears the owner flag; the last enabled owner cannot be cleared.
func (s *Store) SetOwner(ctx context.Context, id int64, on bool) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var owner bool
		var disabled sql.NullString
		err := tx.QueryRowContext(ctx, "SELECT is_owner, disabled_at FROM core_users WHERE id = ?", id).Scan(&owner, &disabled)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !on && owner && !disabled.Valid {
			if n, err := otherOwners(ctx, tx, id); err != nil {
				return err
			} else if n == 0 {
				return ErrLastOwner
			}
		}
		_, err = tx.ExecContext(ctx, "UPDATE core_users SET is_owner = ? WHERE id = ?", on, id)
		return err
	})
}

// SetDisabled disables or re-enables an account; disabling revokes its sessions
// and is refused for the last enabled owner.
func (s *Store) SetDisabled(ctx context.Context, id int64, off bool) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		var owner bool
		err := tx.QueryRowContext(ctx, "SELECT is_owner FROM core_users WHERE id = ?", id).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !off {
			_, err = tx.ExecContext(ctx, "UPDATE core_users SET disabled_at = NULL WHERE id = ?", id)
			return err
		}
		if owner {
			if n, err := otherOwners(ctx, tx, id); err != nil {
				return err
			} else if n == 0 {
				return ErrLastOwner
			}
		}
		if _, err := tx.ExecContext(ctx,
			"UPDATE core_users SET disabled_at = ? WHERE id = ? AND disabled_at IS NULL", s.stamp(), id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM core_sessions WHERE user_id = ?", id)
		return err
	})
}

// maxEmailBytes bounds the lookup key of a sign-in attempt.
const maxEmailBytes = 320

// Authenticate checks an email and password. Unknown, wrong and disabled all give
// ErrBadCredentials; an unknown email still costs one hash so timing does not tell.
func (s *Store) Authenticate(ctx context.Context, email, pw string) (User, error) {
	email = NormalizeEmail(email)
	if len(pw) > maxPasswordBytes || len(email) > maxEmailBytes {
		return User{}, ErrBadCredentials
	}
	var hash string
	var disabled sql.NullString
	var id int64
	err := s.db.QueryRowContext(ctx,
		"SELECT id, password_hash, disabled_at FROM core_users WHERE email = ?", email).Scan(&id, &hash, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		burnHash(pw)
		return User{}, ErrBadCredentials
	}
	if err != nil {
		return User{}, fmt.Errorf("auth: authenticate: %w", err)
	}
	if !VerifyPassword(hash, pw) || disabled.Valid {
		return User{}, ErrBadCredentials
	}
	return s.UserByID(ctx, id)
}
