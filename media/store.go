// Package media keeps the sites' files: rows in core_media, originals in a storage driver,
// served at /_media/<pid>/<safe name> on the site's own host and to the admin through its API.
package media

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/media/kinds"
	"openholm.com/core/media/storage"
	"openholm.com/core/module"
)

// Permissions (core): upload and use files; change the library and what goes live.
const (
	PermUpload = "media.upload"
	PermManage = "media.manage"
)

// Kinds of file (package kinds holds the one list).
const (
	KindImage = kinds.Image
	KindGIF   = kinds.GIF
	KindSVG   = kinds.SVG
	KindPDF   = kinds.PDF
	KindVideo = kinds.Video
)

var (
	// ErrNotFound is a pid the site does not have.
	ErrNotFound = errors.New("media: not found")
	// ErrDuplicate is a file whose sha256 and copy number the site already has among its live files.
	ErrDuplicate = errors.New("media: duplicate")
)

const timeFormat = "2006-01-02T15:04:05Z"

// maxKeyName caps, in UTF-8 bytes, the name part of a storage key ("<pid>-" excluded), so the key's last
// segment stays under the 255-byte NAME_MAX of ext4/overlayfs for names in any script.
const maxKeyName = 200

var pidRe = regexp.MustCompile(`^[0-9a-f]{12}$`)

// ValidPID reports whether pid has the shape of a media id: 12 lowercase hex characters.
func ValidPID(pid string) bool { return pidRe.MatchString(pid) }

// IsPicture reports whether files of kind are pictures: shown by img, and needing alt text where used.
func IsPicture(kind string) bool { return kinds.IsPicture(kind) }

// Item is one stored file. Zero means unknown or none for Width, Height, Pages, PosterID, CreatedBy and
// UpdatedBy; an empty Color is none; a zero TrashedAt is not trashed.
type Item struct {
	ID     int64
	PID    string // public id, 12 lowercase hex characters
	SiteID int64
	Kind   string // KindImage, KindGIF, KindSVG, KindPDF or KindVideo
	MIME   string
	Name   string // display name, as uploaded
	Size   int64
	SHA256 string // hex
	// CopyN tells apart files with equal bytes kept on purpose ("Upload copy"); 0 for the first.
	CopyN                int
	Width, Height, Pages int
	Color                string // dominant colour, "#rrggbb"
	FocalX, FocalY       float64
	PosterID             int64 // a video's poster image
	StorageKey           string
	Hidden               bool  // left out of pickers, still served
	FolderID             int64 // the library folder holding the file; 0 for none
	TrashedAt            time.Time
	CreatedAt, UpdatedAt time.Time
	CreatedBy, UpdatedBy int64
}

// Version is the first 8 hex characters of the file's sha256: it changes when the bytes do (Replace) and on no other
// change, so the admin can ask for a picture again exactly when the picture is another.
func (it Item) Version() string {
	if len(it.SHA256) > 8 {
		return it.SHA256[:8]
	}
	return it.SHA256
}

// FileName is the name in the file's URL.
func (it Item) FileName() string { return SafeName(it.Name) }

// Path is the file's address on its site, served by the core: /_media/<pid>/<safe name>, escaped.
func (it Item) Path() string { return "/_media/" + it.PID + "/" + url.PathEscape(it.FileName()) }

// Public are a file's addresses on the public media host, for published pages. The zero value is a file the core serves.
type Public struct {
	Original string            // absolute; "" for the core's
	Variants map[string]string // absolute, of the uploaded variants by the name they are recorded under
}

// URL is the original's address on a published page: the public one, else the core's (Path).
func (it Item) URL(pub Public) string {
	if pub.Original != "" {
		return pub.Original
	}
	return it.Path()
}

// PublicOf gives the public addresses of it: the original's, which is in the bucket when its row says so, and those of the
// recorded variants. They are zero without a public URL, with storage local and for a file in the trash. It asks the
// database once, for a file that has variants.
func (s *Store) PublicOf(ctx context.Context, it Item) (Public, error) {
	if !s.uploads() || it.Trashed() {
		return Public{}, nil
	}
	pub := Public{Original: s.publicURL(it.StorageKey)}
	if !it.HasVariants() {
		return pub, nil
	}
	rec, err := s.recorded(ctx, s.db, it.ID)
	if err != nil {
		return Public{}, err
	}
	pub.Variants = make(map[string]string, len(rec))
	for name, key := range rec {
		pub.Variants[name] = s.publicURL(key)
	}
	return pub, nil
}

// publicURL is the public address of an object: the key escaped part by part under the public base.
func (s *Store) publicURL(key string) string {
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return s.publicBase + "/" + strings.Join(parts, "/")
}

// Trashed reports whether the file is in the trash.
func (it Item) Trashed() bool { return !it.TrashedAt.IsZero() }

// Store keeps the media rows and their originals.
type Store struct {
	db  *bun.DB
	drv storage.Driver
	now func() time.Time
	// remote: the storage is a bucket; publicBase is what browsers load it from, "" for the core (SetRemote).
	remote     bool
	publicBase string
	// deleteTimeout is how long a drain waits for one delete (tests shorten it).
	deleteTimeout time.Duration
	// fileTimeout is how long Verify, RestoreFromTar and WriteTar take for one file (tests shorten it).
	fileTimeout time.Duration
	// flightTimeout is how long an on-demand build or fetch may take (tests shorten it).
	flightTimeout time.Duration
	// onQueued, when set, runs after a change queued deletes from the bucket (SetOnQueued).
	onQueued func()
	// onBuilt, when set, runs after a build left variants to upload (SetOnBuilt).
	onBuilt func(siteID int64, pid string)
	// onForgotten, when set, runs after rows of uploaded variants went (SetOnForgotten).
	onForgotten func(siteID int64, pid string)
	// slot admits one image decode or encode at a time (memory budget): uploads take it, and so must every
	// other image work.
	slot chan struct{}
	// waiting counts callers blocked on the slot; a background build gives the slot up between encodes when one is.
	waiting atomic.Int32
	// cacheDir keeps the variants: <cacheDir>/<pid>/<preset hash>/<size>.<hash8>.<ext> ("": none are kept).
	cacheDir string
	// flights are the on-demand builds and fetches running, by file, so a burst for one variant makes it once.
	flightMu sync.Mutex
	flights  map[string]*flight
	// encodeHook and slotHook, when set (tests), run around every variant encode and every hold of the slot.
	encodeHook, slotHook func() (done func())
	// tmpDir holds uploads while they are checked ("": the system's).
	tmpDir string
	// beforeCreate, when set (tests), runs between an upload's duplicate check and its insert; beforeRecord between a
	// variant's Put and the transaction that records it.
	beforeCreate, beforeRecord func()
}

// NewStore returns a Store over db (core migrations applied) and drv; nil now is time.Now.
func NewStore(db *bun.DB, drv storage.Driver, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, drv: drv, now: now, deleteTimeout: deleteTimeout, fileTimeout: fileTimeout,
		flightTimeout: flightTimeout, slot: make(chan struct{}, 1), flights: map[string]*flight{}}
}

// newPID returns 12 random lowercase hex characters.
func newPID() (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Create stores body as a new file: it sets it.PID, StorageKey, the focal point (centre), the times and
// ID, puts the bytes into storage, then inserts the row. The caller fills SiteID, Kind, MIME, Name, Size,
// SHA256 and what else it knows. A live file of the site with the same SHA256 and CopyN is ErrDuplicate,
// and the bytes are not kept; a storage that does not take them is ErrStorage.
func (s *Store) Create(ctx context.Context, it *Item, body io.Reader) error {
	return s.create(ctx, it, body, false)
}

// create is Create. With asCopy the copy number is not the caller's: the insert's transaction takes the row lock
// media.copy:<site>, then the next number of the bytes among the site's live files (0 when none is
// live), so uploads of a copy at once, on this copy of Openholm or another, each take their own number.
func (s *Store) create(ctx context.Context, it *Item, body io.Reader, asCopy bool) error {
	pid, err := newPID()
	if err != nil {
		return fmt.Errorf("media: pid: %w", err)
	}
	now := s.now().UTC().Truncate(time.Second)
	it.PID, it.FocalX, it.FocalY, it.CreatedAt, it.UpdatedAt, it.UpdatedBy = pid, 0.5, 0.5, now, now, it.CreatedBy
	it.StorageKey = storageKey(it.SiteID, now, pid, it.FileName())
	if err := s.drv.Put(ctx, it.StorageKey, body, it.Size, storage.PutOptions{MIME: it.MIME, CacheControl: storage.CachePublic}); err != nil {
		return fmt.Errorf("media: store %s: %w", it.PID, storageErr(err))
	}
	// The row's times are taken after the bytes are stored: a slow Put must not leave updated_at older than
	// what a backup pull already passed (the pull selects by updated_at). The key keeps the upload's start.
	now = s.now().UTC().Truncate(time.Second)
	it.CreatedAt, it.UpdatedAt = now, now
	insert := func(ctx context.Context, conn bun.IDB) error {
		return conn.QueryRowContext(ctx, `INSERT INTO core_media (pid, site_id, kind, mime, name, size, sha256, copy_n,
		width, height, pages, color, focal_x, focal_y, poster_id, storage_key, hidden, created_at, created_by, created_by_token, updated_at, updated_by, updated_by_token)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			it.PID, it.SiteID, it.Kind, it.MIME, it.Name, it.Size, it.SHA256, it.CopyN,
			nullInt(int64(it.Width)), nullInt(int64(it.Height)), nullInt(int64(it.Pages)), nullStr(it.Color), it.FocalX, it.FocalY,
			nullInt(it.PosterID), it.StorageKey, it.Hidden, now.Format(timeFormat), nullInt(it.CreatedBy), tokenOf(ctx), now.Format(timeFormat), nullInt(it.UpdatedBy), tokenOf(ctx)).Scan(&it.ID)
	}
	if asCopy {
		err = s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
			if err := db.Lock(ctx, tx, "media.copy:"+strconv.FormatInt(it.SiteID, 10)); err != nil {
				return err
			}
			n, err := nextCopy(ctx, tx, it.SiteID, it.SHA256)
			if err != nil {
				return err
			}
			it.CopyN = n
			return insert(ctx, tx)
		})
	} else {
		err = insert(ctx, s.db)
	}
	if err != nil {
		s.discard(ctx, it.StorageKey)
		if db.IsUnique(err, "") {
			if dup, derr := s.liveCopy(ctx, it); derr != nil {
				return fmt.Errorf("media: insert: %w (and %w)", err, derr)
			} else if dup {
				return ErrDuplicate
			}
		}
		return fmt.Errorf("media: insert: %w", err)
	}
	return nil
}

// nextCopy is the copy number a new copy of the bytes sha takes on the site: one past the highest among its live
// files, 0 when none is live.
func nextCopy(ctx context.Context, conn bun.IDB, siteID int64, sha string) (int, error) {
	var top sql.NullInt64
	err := conn.QueryRowContext(ctx, `SELECT MAX(copy_n) FROM core_media WHERE site_id = ? AND sha256 = ? AND trashed_at IS NULL`,
		siteID, sha).Scan(&top)
	if err != nil {
		return 0, fmt.Errorf("media: next copy: %w", err)
	}
	if !top.Valid {
		return 0, nil
	}
	return int(top.Int64) + 1, nil
}

// liveCopy reports whether the site has a live file with its sha256 and copy number: the unique index that
// makes a duplicate, as opposed to another unique column (a pid collision).
func (s *Store) liveCopy(ctx context.Context, it *Item) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM core_media WHERE site_id = ? AND sha256 = ? AND copy_n = ? AND trashed_at IS NULL`,
		it.SiteID, it.SHA256, it.CopyN).Scan(&n)
	return n > 0, err
}

// freshKey is a key no object has had, for new bytes or a new place of the existing file pid:
// <site>/<yyyy>/<mm>/<pid>-<8 hex>-<name>.
func (s *Store) freshKey(siteID int64, pid, fileName string) (string, error) {
	var tag [4]byte
	if _, err := rand.Read(tag[:]); err != nil {
		return "", err
	}
	return storageKey(siteID, s.now().UTC(), pid+"-"+hex.EncodeToString(tag[:]), fileName), nil
}

// storageKey is <site>/<yyyy>/<mm>/<prefix>-<name>, the name cut by keyName.
func storageKey(siteID int64, at time.Time, prefix, fileName string) string {
	return strconv.FormatInt(siteID, 10) + "/" + at.Format("2006/01") + "/" + prefix + "-" + keyName(fileName)
}

// keyName cuts a safe name to maxKeyName bytes on a character boundary, keeping a short extension.
func keyName(name string) string {
	if len(name) <= maxKeyName {
		return name
	}
	stem, ext := name, ""
	if i := strings.LastIndexByte(name, '.'); i > 0 && len(name)-i <= 1+4*maxExt {
		stem, ext = name[:i], name[i:]
	}
	for len(stem)+len(ext) > maxKeyName {
		_, n := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-n]
	}
	return stem + ext
}

func nullInt(v int64) sql.NullInt64   { return sql.NullInt64{Int64: v, Valid: v != 0} }
func nullStr(v string) sql.NullString { return sql.NullString{String: v, Valid: v != ""} }

// tokenOf is the personal access token behind a write: NULL for a signed-in user or the CLI.
func tokenOf(ctx context.Context) sql.NullInt64 { return nullInt(module.ActorFrom(ctx).TokenID) }

const columns = `id, pid, site_id, kind, mime, name, size, sha256, copy_n, COALESCE(width, 0), COALESCE(height, 0),
	COALESCE(pages, 0), COALESCE(color, ''), focal_x, focal_y, COALESCE(poster_id, 0), storage_key, hidden,
	COALESCE(folder_id, 0), COALESCE(trashed_at, ''), created_at, COALESCE(created_by, 0), updated_at, COALESCE(updated_by, 0)`

// Get returns the site's file pid, trashed or not. Another site's file is ErrNotFound.
func (s *Store) Get(ctx context.Context, siteID int64, pid string) (Item, error) {
	if !ValidPID(pid) {
		return Item{}, ErrNotFound
	}
	it, err := scanItem(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM core_media WHERE site_id = ? AND pid = ?`, siteID, pid))
	if errors.Is(err, sql.ErrNoRows) {
		return Item{}, ErrNotFound
	}
	if err != nil {
		return Item{}, fmt.Errorf("media: get %s: %w", pid, err)
	}
	return it, nil
}

// scanItem reads one row of columns.
func scanItem(row interface{ Scan(...any) error }) (Item, error) {
	var it Item
	var trashed, created, updated string
	err := row.Scan(
		&it.ID, &it.PID, &it.SiteID, &it.Kind, &it.MIME, &it.Name, &it.Size, &it.SHA256, &it.CopyN, &it.Width, &it.Height,
		&it.Pages, &it.Color, &it.FocalX, &it.FocalY, &it.PosterID, &it.StorageKey, &it.Hidden,
		&it.FolderID, &trashed, &created, &it.CreatedBy, &updated, &it.UpdatedBy)
	if err != nil {
		return Item{}, err
	}
	for _, t := range []struct {
		s   string
		dst *time.Time
	}{{trashed, &it.TrashedAt}, {created, &it.CreatedAt}, {updated, &it.UpdatedAt}} {
		if t.s == "" {
			continue
		}
		if *t.dst, err = time.Parse(timeFormat, t.s); err != nil {
			return Item{}, fmt.Errorf("time of %s: %w", it.PID, err)
		}
	}
	return it, nil
}

// Open reads the file's original.
func (s *Store) Open(ctx context.Context, it Item) (io.ReadSeekCloser, error) {
	return s.drv.Open(ctx, it.StorageKey)
}
