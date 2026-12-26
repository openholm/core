package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// SessionTTL is how long a session lives after its last refresh.
const SessionTTL = 30 * 24 * time.Hour

// sessionRefresh is how stale last_seen_at must be before a use extends the session.
const sessionRefresh = time.Hour

// newToken returns a random 32-byte token (base64url) and its sha256 hex, the stored id.
func newToken() (token, id string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, tokenID(token), nil
}

func tokenID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NewSession starts a session for userID and returns its token, which is not stored.
func (s *Store) NewSession(ctx context.Context, userID int64, ua, ip string) (string, error) {
	token, id, err := newToken()
	if err != nil {
		return "", err
	}
	now := s.now().UTC()
	// Expired rows are dead weight; sweep them as sessions start.
	if _, err := s.db.ExecContext(ctx, "DELETE FROM core_sessions WHERE expires_at <= ?", now.Format(timeLayout)); err != nil {
		return "", fmt.Errorf("auth: sweep sessions: %w", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO core_sessions (id, user_id, created_at, last_seen_at, expires_at, user_agent, ip)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, userID, now.Format(timeLayout), now.Format(timeLayout), now.Add(SessionTTL).Format(timeLayout), ua, ip); err != nil {
		return "", fmt.Errorf("auth: new session: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE core_users SET last_active_at = ? WHERE id = ?", now.Format(timeLayout), userID); err != nil {
		return "", fmt.Errorf("auth: new session: %w", err)
	}
	return token, nil
}

// Session resolves a token to its user and session id. It returns ErrNoSession for an
// unknown or expired token or a disabled user, and extends a session unused for an hour.
func (s *Store) Session(ctx context.Context, token string) (User, string, error) {
	u, id, _, err := s.SessionUse(ctx, token)
	return u, id, err
}

// SessionUse is Session that also reports whether this use extended the session,
// so the caller can extend the browser cookie to match.
func (s *Store) SessionUse(ctx context.Context, token string) (User, string, bool, error) {
	id := tokenID(token)
	now := s.now().UTC()
	u, lastSeen, err := s.session(ctx, id, now)
	if err != nil {
		return User{}, "", false, err
	}
	userID := u.ID
	extended := now.Sub(parseTime(lastSeen)) >= sessionRefresh
	if extended {
		n := now.Format(timeLayout)
		if _, err := s.db.ExecContext(ctx,
			"UPDATE core_sessions SET last_seen_at = ?, expires_at = ? WHERE id = ?", n, now.Add(SessionTTL).Format(timeLayout), id); err != nil {
			return User{}, "", false, fmt.Errorf("auth: extend session: %w", err)
		}
		if _, err := s.db.ExecContext(ctx, "UPDATE core_users SET last_active_at = ? WHERE id = ?", n, userID); err != nil {
			return User{}, "", false, fmt.Errorf("auth: extend session: %w", err)
		}
		t := now.Truncate(time.Second)
		u.LastActiveAt = &t
	}
	return u, id, extended, nil
}

// SessionPeek is the user of a live session, which it leaves as it is: it does not count as a use. ErrNoSession as
// Session.
func (s *Store) SessionPeek(ctx context.Context, token string) (User, error) {
	u, _, err := s.session(ctx, tokenID(token), s.now().UTC())
	return u, err
}

// session reads the user of the session id and when it was last used.
func (s *Store) session(ctx context.Context, id string, now time.Time) (u User, lastSeen string, err error) {
	var expires string
	var userID int64
	err = s.db.QueryRowContext(ctx,
		"SELECT user_id, last_seen_at, expires_at FROM core_sessions WHERE id = ?", id).Scan(&userID, &lastSeen, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, "", ErrNoSession
	}
	if err != nil {
		return User{}, "", fmt.Errorf("auth: session: %w", err)
	}
	if !parseTime(expires).After(now) {
		return User{}, "", ErrNoSession
	}
	u, err = s.UserByID(ctx, userID)
	if errors.Is(err, ErrNotFound) || (err == nil && u.DisabledAt != nil) {
		return User{}, "", ErrNoSession
	}
	if err != nil {
		return User{}, "", err
	}
	return u, lastSeen, nil
}

// RevokeSession ends the session of a token; an unknown token is not an error.
func (s *Store) RevokeSession(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM core_sessions WHERE id = ?", tokenID(token))
	return err
}

// RevokeOtherSessions ends every session of userID except the one with id keepID
// and returns how many it ended.
func (s *Store) RevokeOtherSessions(ctx context.Context, userID int64, keepID string) (int, error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM core_sessions WHERE user_id = ? AND id <> ?", userID, keepID)
	if err != nil {
		return 0, fmt.Errorf("auth: revoke other sessions: %w", err)
	}
	n, err := res.RowsAffected()
	return int(n), err
}
