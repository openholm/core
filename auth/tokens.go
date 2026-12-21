package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"
)

// Purpose says what a one-time link does.
type Purpose string

const (
	PurposeReset  Purpose = "reset"
	PurposeInvite Purpose = "invite"
)

// Lifetimes of one-time links.
const (
	ResetTTL  = time.Hour
	InviteTTL = 7 * 24 * time.Hour
)

// Invite is what an invite link carries. The role is assigned by the caller.
type Invite struct {
	Email          string
	SiteID, RoleID int64
	CreatedBy      int64
	Locales        []string // languages the member is limited to; nil is all
}

// nullable maps the zero id to NULL.
func nullable(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// insertToken stores a link and returns its raw token, which is not stored.
func (s *Store) insertToken(ctx context.Context, p Purpose, userID int64, inv Invite, ttl time.Duration) (string, error) {
	token, id, err := newToken()
	if err != nil {
		return "", err
	}
	now := s.now().UTC()
	var email any
	if inv.Email != "" {
		email = NormalizeEmail(inv.Email)
	}
	// Expired and used links are dead weight; sweep them as links are made.
	if _, err := s.db.ExecContext(ctx,
		"DELETE FROM core_tokens WHERE expires_at <= ? OR used_at IS NOT NULL", now.Format(timeLayout)); err != nil {
		return "", fmt.Errorf("auth: sweep tokens: %w", err)
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO core_tokens (id, purpose, user_id, email, site_id, role_id, created_by, locales, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, string(p), nullable(userID), email, nullable(inv.SiteID), nullable(inv.RoleID), nullable(inv.CreatedBy),
		encodeLocales(inv.Locales), now.Format(timeLayout), now.Add(ttl).Format(timeLayout))
	if err != nil {
		return "", fmt.Errorf("auth: new token: %w", err)
	}
	return token, nil
}

// NewResetToken makes a password reset link token for userID, valid for ResetTTL.
func (s *Store) NewResetToken(ctx context.Context, userID int64) (string, error) {
	if _, err := s.UserByID(ctx, userID); err != nil {
		return "", err
	}
	return s.insertToken(ctx, PurposeReset, userID, Invite{}, ResetTTL)
}

// NewInviteToken makes an invite link token, valid for InviteTTL.
func (s *Store) NewInviteToken(ctx context.Context, inv Invite) (string, error) {
	if NormalizeEmail(inv.Email) == "" {
		return "", errors.New("auth: invite needs an email")
	}
	return s.insertToken(ctx, PurposeInvite, 0, inv, InviteTTL)
}

// tokenRow is a live (unused, unexpired) link.
type tokenRow struct {
	id     string
	userID int64
	inv    Invite
}

// live reads the link of a purpose; ErrTokenInvalid when unknown, used or expired.
func (s *Store) live(ctx context.Context, p Purpose, token string) (tokenRow, error) {
	r := tokenRow{id: tokenID(token)}
	var user, site, role, by sql.NullInt64
	var email sql.NullString
	var locales string
	err := s.db.QueryRowContext(ctx,
		`SELECT user_id, email, site_id, role_id, created_by, locales FROM core_tokens
		 WHERE id = ? AND purpose = ? AND used_at IS NULL AND expires_at > ?`,
		r.id, string(p), s.stamp()).Scan(&user, &email, &site, &role, &by, &locales)
	if errors.Is(err, sql.ErrNoRows) {
		return tokenRow{}, ErrTokenInvalid
	}
	if err != nil {
		return tokenRow{}, fmt.Errorf("auth: read token: %w", err)
	}
	l, err := decodeLocales(locales)
	if err != nil {
		return tokenRow{}, fmt.Errorf("auth: read token: %w", err)
	}
	r.userID = user.Int64
	r.inv = Invite{Email: email.String, SiteID: site.Int64, RoleID: role.Int64, CreatedBy: by.Int64, Locales: l}
	return r, nil
}

// claim marks the link used inside tx; ErrTokenInvalid when another call got it first.
func (s *Store) claim(ctx context.Context, tx bun.Tx, id string) error {
	res, err := tx.ExecContext(ctx,
		"UPDATE core_tokens SET used_at = ? WHERE id = ? AND used_at IS NULL AND expires_at > ?", s.stamp(), id, s.stamp())
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrTokenInvalid
	}
	return nil
}

// PeekInvite returns what an invite link carries without using it.
func (s *Store) PeekInvite(ctx context.Context, token string) (Invite, error) {
	r, err := s.live(ctx, PurposeInvite, token)
	return r.inv, err
}

// UseReset sets a new password through a reset link, once. It revokes the user's sessions.
// A weak password is refused before the link is touched, so the link stays usable.
func (s *Store) UseReset(ctx context.Context, token, newPw string) (User, error) {
	r, err := s.live(ctx, PurposeReset, token)
	if err != nil {
		return User{}, err
	}
	if err := CheckPasswordRules(newPw); err != nil {
		return User{}, err
	}
	hash, err := HashPassword(newPw)
	if err != nil {
		return User{}, err
	}
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := s.claim(ctx, tx, r.id); err != nil {
			return err
		}
		return setPassword(ctx, tx, r.userID, hash)
	})
	if err != nil {
		return User{}, err
	}
	return s.UserByID(ctx, r.userID)
}

// UseInvite creates the account an invite link is for, once. The caller assigns the role.
// A weak password is refused before the link is touched, so the link stays usable.
func (s *Store) UseInvite(ctx context.Context, token, name, pw string) (User, Invite, error) {
	r, err := s.live(ctx, PurposeInvite, token)
	if err != nil {
		return User{}, Invite{}, err
	}
	if err := CheckPasswordRules(pw); err != nil {
		return User{}, Invite{}, err
	}
	hash, err := HashPassword(pw)
	if err != nil {
		return User{}, Invite{}, err
	}
	var u User
	err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if err := s.claim(ctx, tx, r.id); err != nil {
			return err
		}
		u, err = s.insertUser(ctx, tx, r.inv.Email, name, hash, false)
		return err
	})
	if err != nil {
		return User{}, Invite{}, err
	}
	return u, r.inv, nil
}
