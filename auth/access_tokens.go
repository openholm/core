package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
)

var (
	ErrInvalidToken   = errors.New("auth: access token is invalid, revoked or expired")
	ErrTokenNameTaken = errors.New("auth: access token name already in use")
	ErrTokenName      = errors.New("auth: access token name must be 1 to 80 characters")
	ErrTokenNotFound  = errors.New("auth: access token not found")
)

const (
	accessTokenPrefix     = "openholm_pat_"
	accessTokenListPrefix = len(accessTokenPrefix) + 4 // characters of the secret kept for display
	accessTokenNameMax    = 80
	accessTokenRandom     = 32 // random bytes in a secret
	accessTokenTouch      = time.Minute
	accessTokenKeep       = 30 * 24 * time.Hour // how long a dead token stays in the list
)

// AccessToken is a personal access token; the secret is never kept, only its hash.
type AccessToken struct {
	ID, UserID                       int64
	Name, Prefix                     string
	AllSites, MayPublish             bool
	MaySettings                      bool    // may change site settings, menus, modules and the like (never users or roles)
	Sites                            []int64 // sites reached when AllSites is false
	ExpiresAt, LastUsedAt, RevokedAt *time.Time
	LastUsedIP                       string
	CreatedAt                        time.Time
}

// Reaches reports whether the token may act on the site.
func (t AccessToken) Reaches(siteID int64) bool {
	return t.AllSites || slices.Contains(t.Sites, siteID)
}

// NewAccessToken is what CreateAccessToken needs.
type NewAccessToken struct {
	UserID               int64
	Name                 string
	AllSites, MayPublish bool
	MaySettings          bool
	Sites                []int64 // ignored when AllSites is set
	ExpiresAt            *time.Time
}

const accessTokenCols = "id, user_id, name, prefix, all_sites, may_publish, may_settings, expires_at, last_used_at, last_used_ip, created_at, revoked_at"

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func fmtTime(t time.Time) string { return t.UTC().Format(timeLayout) }

func optTime(ns sql.NullString) *time.Time {
	if !ns.Valid {
		return nil
	}
	t := parseTime(ns.String)
	return &t
}

// scanAccessToken reads the accessTokenCols columns; Sites is filled by loadSites.
func scanAccessToken(r rowScanner) (AccessToken, error) {
	var t AccessToken
	var exp, used, usedIP, created, revoked sql.NullString
	if err := r.Scan(&t.ID, &t.UserID, &t.Name, &t.Prefix, &t.AllSites, &t.MayPublish, &t.MaySettings, &exp, &used, &usedIP, &created, &revoked); err != nil {
		return AccessToken{}, err
	}
	t.ExpiresAt, t.LastUsedAt, t.RevokedAt = optTime(exp), optTime(used), optTime(revoked)
	t.LastUsedIP = usedIP.String
	t.CreatedAt = parseTime(created.String)
	return t, nil
}

// loadSites fills Sites of every token with one query.
func (s *Store) loadSites(ctx context.Context, tokens []AccessToken) error {
	if len(tokens) == 0 {
		return nil
	}
	ids := make([]int64, len(tokens))
	at := map[int64]int{}
	for i, t := range tokens {
		ids[i], at[t.ID] = t.ID, i
	}
	rows, err := s.db.QueryContext(ctx,
		"SELECT token_id, site_id FROM core_access_token_sites WHERE token_id IN (?) ORDER BY site_id", bun.In(ids))
	if err != nil {
		return fmt.Errorf("auth: token sites: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var tid, sid int64
		if err := rows.Scan(&tid, &sid); err != nil {
			return fmt.Errorf("auth: token sites: %w", err)
		}
		i := at[tid]
		tokens[i].Sites = append(tokens[i].Sites, sid)
	}
	return rows.Err()
}

// CreateAccessToken stores a token and returns it with its secret, which is shown once and not kept.
func (s *Store) CreateAccessToken(ctx context.Context, in NewAccessToken) (AccessToken, string, error) {
	name := strings.TrimSpace(in.Name)
	if n := utf8.RuneCountInString(name); n < 1 || n > accessTokenNameMax {
		return AccessToken{}, "", ErrTokenName
	}
	raw := make([]byte, accessTokenRandom)
	if _, err := rand.Read(raw); err != nil {
		return AccessToken{}, "", err
	}
	secret := accessTokenPrefix + base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
	t := AccessToken{
		UserID: in.UserID, Name: name, Prefix: secret[:accessTokenListPrefix],
		AllSites: in.AllSites, MayPublish: in.MayPublish, MaySettings: in.MaySettings,
		CreatedAt: s.now().UTC().Truncate(time.Second),
	}
	if in.ExpiresAt != nil {
		e := in.ExpiresAt.UTC().Truncate(time.Second)
		t.ExpiresAt = &e
	}
	if !in.AllSites {
		t.Sites = slices.Clone(in.Sites)
		slices.Sort(t.Sites)
		t.Sites = slices.Compact(t.Sites)
	}
	var exp any
	if t.ExpiresAt != nil {
		exp = fmtTime(*t.ExpiresAt)
	}
	err := s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		err := tx.QueryRowContext(ctx,
			`INSERT INTO core_access_tokens (user_id, name, prefix, hash, all_sites, may_publish, may_settings, expires_at, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			t.UserID, t.Name, t.Prefix, hashSecret(secret), t.AllSites, t.MayPublish, t.MaySettings, exp, fmtTime(t.CreatedAt)).Scan(&t.ID)
		if err != nil {
			return err
		}
		for _, site := range t.Sites {
			if _, err := tx.ExecContext(ctx,
				"INSERT INTO core_access_token_sites (token_id, site_id) VALUES (?, ?)", t.ID, site); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if db.IsUnique(err, "name") {
			return AccessToken{}, "", ErrTokenNameTaken
		}
		return AccessToken{}, "", fmt.Errorf("auth: create access token: %w", err)
	}
	return t, secret, nil
}

// VerifyAccessToken resolves a secret to its token and user. ErrInvalidToken covers every
// failure: unknown, malformed, revoked, expired, or a disabled user.
func (s *Store) VerifyAccessToken(ctx context.Context, secret string) (User, AccessToken, error) {
	if !strings.HasPrefix(secret, accessTokenPrefix) {
		return User{}, AccessToken{}, ErrInvalidToken
	}
	t, err := scanAccessToken(s.db.QueryRowContext(ctx,
		"SELECT "+accessTokenCols+" FROM core_access_tokens WHERE hash = ?", hashSecret(secret)))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, AccessToken{}, ErrInvalidToken
	}
	if err != nil {
		return User{}, AccessToken{}, fmt.Errorf("auth: read access token: %w", err)
	}
	if t.RevokedAt != nil || (t.ExpiresAt != nil && !t.ExpiresAt.After(s.now())) {
		return User{}, AccessToken{}, ErrInvalidToken
	}
	u, err := s.UserByID(ctx, t.UserID)
	if errors.Is(err, ErrNotFound) || (err == nil && u.DisabledAt != nil) {
		return User{}, AccessToken{}, ErrInvalidToken
	}
	if err != nil {
		return User{}, AccessToken{}, err
	}
	list := []AccessToken{t}
	if err := s.loadSites(ctx, list); err != nil {
		return User{}, AccessToken{}, err
	}
	return u, list[0], nil
}

// TouchDue reports whether a use of t should be recorded: it was never used, or not in the last minute. Callers skip
// TouchAccessToken otherwise, which spares a write per call; the UPDATE keeps the same guard.
func (s *Store) TouchDue(t AccessToken) bool {
	return t.LastUsedAt == nil || t.LastUsedAt.Before(s.now().Add(-accessTokenTouch))
}

// TouchAccessToken records a use from ip, at most once a minute per token.
func (s *Store) TouchAccessToken(ctx context.Context, id int64, ip string) error {
	now := s.now()
	_, err := s.db.ExecContext(ctx,
		`UPDATE core_access_tokens SET last_used_at = ?, last_used_ip = ?
		 WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`,
		fmtTime(now), ip, id, fmtTime(now.Add(-accessTokenTouch)))
	if err != nil {
		return fmt.Errorf("auth: touch access token: %w", err)
	}
	return nil
}

// ListAccessTokens returns the tokens of userID (0 = every user), newest first. Tokens revoked
// or expired more than 30 days ago are left out.
func (s *Store) ListAccessTokens(ctx context.Context, userID int64) ([]AccessToken, error) {
	cutoff := fmtTime(s.now().Add(-accessTokenKeep))
	rows, err := s.db.QueryContext(ctx,
		"SELECT "+accessTokenCols+` FROM core_access_tokens
		 WHERE (? = 0 OR user_id = ?)
		   AND (revoked_at IS NULL OR revoked_at > ?)
		   AND (expires_at IS NULL OR expires_at > ?)
		 ORDER BY created_at DESC, id DESC`, userID, userID, cutoff, cutoff)
	if err != nil {
		return nil, fmt.Errorf("auth: list access tokens: %w", err)
	}
	defer rows.Close()
	var out []AccessToken
	for rows.Next() {
		t, err := scanAccessToken(rows)
		if err != nil {
			return nil, fmt.Errorf("auth: list access tokens: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.loadSites(ctx, out)
}

// RevokeAccessToken revokes a token of userID (0 = any user). ErrTokenNotFound when the id is
// not that user's. Revoking twice keeps the first time.
func (s *Store) RevokeAccessToken(ctx context.Context, id, userID int64) error {
	res, err := s.db.ExecContext(ctx,
		"UPDATE core_access_tokens SET revoked_at = COALESCE(revoked_at, ?) WHERE id = ? AND (? = 0 OR user_id = ?)",
		s.stamp(), id, userID, userID)
	if err != nil {
		return fmt.Errorf("auth: revoke access token: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrTokenNotFound
	}
	return nil
}

// AccessTokenNames returns the name of each given token in one query, revoked tokens included.
// Unknown ids are left out.
func (s *Store) AccessTokenNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, name FROM core_access_tokens WHERE id IN (?)", bun.In(ids))
	if err != nil {
		return nil, fmt.Errorf("auth: access token names: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("auth: access token names: %w", err)
		}
		out[id] = name
	}
	return out, rows.Err()
}
