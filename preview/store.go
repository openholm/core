// Package preview keeps the tokens that let a site host render the draft of one entry,
// and the bridge script the preview page talks to the admin editor with.
package preview

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/uptrace/bun"
)

// Token kinds: the editor's preview panel (short-lived, renewed) and share links.
const (
	KindPanel = "panel"
	KindShare = "share"
)

var (
	// ErrExpired is returned by Resolve for an unknown, expired or revoked token.
	ErrExpired = errors.New("preview token expired")
	// ErrNotFound is returned by Revoke for a token that is not a live one of the site.
	ErrNotFound = errors.New("preview token not found")
)

const timeLayout = "2006-01-02T15:04:05Z"

// rawLen is the length of a raw token: 32 random bytes in unpadded base64url.
const rawLen = 43

// Token is a stored preview token. ID is the hash of the raw token, safe to show.
type Token struct {
	ID                   string
	SiteID               int64
	Type, EntryID, Kind  string
	CreatedBy            *int64
	CreatedAt, ExpiresAt time.Time
	// ShowContact: a share link shows its author's name and email to the guest.
	ShowContact bool
	// Raw is the raw token, set by List when the stored sealed copy opens with the store's key; "" otherwise.
	Raw string
}

// Store persists preview tokens.
type Store struct {
	db     *bun.DB
	now    func() time.Time
	keyMu  sync.Mutex
	key    []byte                 // seals share tokens so List can return them; nil: nothing is sealed
	keyFor func() ([]byte, error) // finds the key on first use; see SetKeyFunc
}

// NewStore returns a Store over db (core migrations applied); now is the clock.
func NewStore(db *bun.DB, now func() time.Time) *Store { return &Store{db: db, now: now} }

// SetKey sets the key (32 bytes) that seals new share tokens and opens stored ones. Call it before the store is used.
func (s *Store) SetKey(key []byte) { s.key = key }

// SetKeyFunc sets how the store finds its key, asked on first use, when the database is migrated (the key lives in
// it). A failure is logged and the store works without a key, as without SetKey; it is asked again on the next use.
// Call it before the store is used.
func (s *Store) SetKeyFunc(f func() ([]byte, error)) { s.keyFor = f }

// sealKey returns the key, nil when there is none.
func (s *Store) sealKey() []byte {
	s.keyMu.Lock()
	defer s.keyMu.Unlock()
	if s.key == nil && s.keyFor != nil {
		key, err := s.keyFor()
		if err != nil {
			slog.Error("preview key: share links cannot be shown again", "err", err)
			return nil
		}
		s.key = key
	}
	return s.key
}

func hash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// validRaw reports whether raw has the shape of a token, so junk never reaches the database.
func validRaw(raw string) bool {
	if len(raw) != rawLen {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(raw)
	return err == nil
}

// Create stores a token for the draft of one entry and returns the raw token, which is not stored.
// by is the user making it; 0 means none. showContact: a share link shows by's name and email to the guest.
func (s *Store) Create(ctx context.Context, siteID int64, typ, entryID, kind string, ttl time.Duration, by int64, showContact bool) (string, error) {
	if kind != KindPanel && kind != KindShare {
		return "", fmt.Errorf("preview: unknown kind %q", kind)
	}
	if ttl <= 0 {
		return "", errors.New("preview: ttl must be positive")
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	raw := base64.RawURLEncoding.EncodeToString(b)
	now := s.now().UTC()
	// Dead tokens are dead weight; sweep them as tokens are made.
	if _, err := s.db.ExecContext(ctx,
		"DELETE FROM core_preview_tokens WHERE expires_at <= ? OR revoked_at IS NOT NULL", now.Format(timeLayout)); err != nil {
		return "", fmt.Errorf("preview: sweep: %w", err)
	}
	var createdBy any
	if by != 0 {
		createdBy = by
	}
	// Only a share link is shown again; a panel token is renewed by the editor and never listed.
	var enc any
	if kind == KindShare {
		if key := s.sealKey(); key != nil {
			sealed, err := seal(key, raw)
			if err != nil {
				return "", fmt.Errorf("preview: seal: %w", err)
			}
			enc = sealed
		}
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO core_preview_tokens (token_hash, site_id, coll_type, entry_id, kind, created_by, created_at, expires_at, show_contact, token_enc)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		hash(raw), siteID, typ, entryID, kind, createdBy, now.Format(timeLayout), now.Add(ttl).Format(timeLayout), showContact, enc); err != nil {
		return "", fmt.Errorf("preview: create: %w", err)
	}
	return raw, nil
}

const tokenCols = "token_hash, site_id, coll_type, entry_id, kind, created_by, created_at, expires_at, show_contact"

// scan reads tokenCols, then extra (columns the query selects after them).
func scan(row interface{ Scan(...any) error }, extra ...any) (Token, error) {
	var t Token
	var by sql.NullInt64
	var created, expires string
	if err := row.Scan(append([]any{&t.ID, &t.SiteID, &t.Type, &t.EntryID, &t.Kind, &by, &created, &expires, &t.ShowContact}, extra...)...); err != nil {
		return Token{}, err
	}
	if by.Valid {
		t.CreatedBy = &by.Int64
	}
	var err error
	if t.CreatedAt, err = time.Parse(timeLayout, created); err != nil {
		return Token{}, err
	}
	if t.ExpiresAt, err = time.Parse(timeLayout, expires); err != nil {
		return Token{}, err
	}
	return t, nil
}

// Resolve returns the live token for raw at now; ErrExpired when it is unknown, expired or revoked.
func (s *Store) Resolve(ctx context.Context, raw string, now time.Time) (Token, error) {
	if !validRaw(raw) {
		return Token{}, ErrExpired
	}
	t, err := scan(s.db.QueryRowContext(ctx,
		"SELECT "+tokenCols+" FROM core_preview_tokens WHERE token_hash = ? AND revoked_at IS NULL AND expires_at > ?",
		hash(raw), now.UTC().Format(timeLayout)))
	if errors.Is(err, sql.ErrNoRows) {
		return Token{}, ErrExpired
	}
	if err != nil {
		return Token{}, fmt.Errorf("preview: resolve: %w", err)
	}
	return t, nil
}

// List returns the live share links of one entry, newest first. Raw is set on the links whose sealed token opens
// with the store's key; one that does not (made before sealing, another key) simply has none.
func (s *Store) List(ctx context.Context, siteID int64, typ, entryID string) ([]Token, error) {
	// Before the query: finding the key reads the database, and a cursor held open would block that on one connection.
	key := s.sealKey()
	rows, err := s.db.QueryContext(ctx,
		"SELECT "+tokenCols+`, token_enc FROM core_preview_tokens
		 WHERE site_id = ? AND coll_type = ? AND entry_id = ? AND kind = ? AND revoked_at IS NULL AND expires_at > ?
		 ORDER BY created_at DESC, expires_at DESC`,
		siteID, typ, entryID, KindShare, s.now().UTC().Format(timeLayout))
	if err != nil {
		return nil, fmt.Errorf("preview: list: %w", err)
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		var enc sql.NullString
		t, err := scan(rows, &enc)
		if err != nil {
			return nil, fmt.Errorf("preview: list: %w", err)
		}
		if enc.Valid && key != nil {
			if raw, err := unseal(key, enc.String); err == nil {
				t.Raw = raw
			}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Revoke ends a live token of the site by its ID; ErrNotFound when there is none.
func (s *Store) Revoke(ctx context.Context, siteID int64, id string) error {
	res, err := s.db.ExecContext(ctx,
		"UPDATE core_preview_tokens SET revoked_at = ? WHERE token_hash = ? AND site_id = ? AND revoked_at IS NULL",
		s.now().UTC().Format(timeLayout), id, siteID)
	if err != nil {
		return fmt.Errorf("preview: revoke: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("preview: revoke: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
