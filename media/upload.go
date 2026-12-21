package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"openholm.com/core/theme"
)

// Upload limits; the pixel cap keeps decoding inside the memory budget.
const (
	MaxSize   = 32 << 20   // bytes per file
	MaxPixels = 25_000_000 // pixels per image
)

var (
	// ErrTooLarge is a file over MaxSize.
	ErrTooLarge = errors.New("media: file over 32 MB")
	// ErrTooManyPixels is an image over MaxPixels (or one whose decoded pixels would take more memory than
	// MaxPixels of 8-bit RGBA).
	ErrTooManyPixels = errors.New("media: image over 25 megapixels")
	// ErrTurnTooLarge is a WebP with an EXIF turn over theme.VariantMaxPixels: turning it upright re-encodes it,
	// which would not fit the memory budget.
	ErrTurnTooLarge = fmt.Errorf("media: a WebP image that needs turning upright can be at most %d megapixels",
		theme.VariantMaxPixels/1_000_000)
	// ErrUnsupported is a file that is not a valid JPEG, PNG, WebP, GIF, SVG, PDF or MP4.
	ErrUnsupported = errors.New("media: unsupported file type")
)

// maxDisplayName caps the display name, in characters.
const maxDisplayName = 255

// UploadInput is a new file for a site. Name is the display name as uploaded; By is the uploader (0: none).
// Copy keeps the file even when the site has the same bytes already ("Upload copy").
type UploadInput struct {
	SiteID int64
	Name   string
	Body   io.Reader
	By     int64
	Copy   bool
}

// DuplicateError is an upload whose bytes the site already has among its live files; Existing is that file.
// errors.Is(err, ErrDuplicate) holds for it.
type DuplicateError struct{ Existing Item }

func (e *DuplicateError) Error() string        { return "media: duplicate of " + e.Existing.PID }
func (e *DuplicateError) Is(target error) bool { return target == ErrDuplicate }

// Upload checks, cleans and stores a new file. The type comes from the content, never the
// name. Images are refused over MaxPixels from their header, before any pixel is decoded; JPEG, PNG and
// WebP lose their metadata (EXIF, GPS, XMP, comments) and are turned upright by their EXIF orientation;
// SVG is sanitised; an MP4 loses its location; a PDF gets its page count; GIF is kept as it is. The duplicate check runs
// on the stored bytes: the same bytes as a live file of the site are a *DuplicateError unless in.Copy.
func (s *Store) Upload(ctx context.Context, in UploadInput) (Item, error) {
	return s.upload(ctx, in, "")
}

// upload is Upload; a non-empty only refuses every other kind as ErrUnsupported before anything is kept.
func (s *Store) upload(ctx context.Context, in UploadInput, only string) (Item, error) {
	p, err := s.prepare(ctx, in.Body, only)
	if err != nil {
		return Item{}, err
	}
	defer p.done()
	it := p.it
	it.SiteID, it.Name, it.CreatedBy = in.SiteID, displayName(in.Name), in.By
	return s.createUnique(ctx, it, in.Copy, p.body)
}

// prepared is an upload checked and cleaned: what the row learns of its bytes (Kind, MIME, Size, SHA256 and the
// measures of its kind), and the bytes to keep. done removes the spooled copy.
type prepared struct {
	it   Item
	body func() io.Reader
	done func()
}

// prepare spools body and runs the checks of its kind (see Upload); a non-empty only refuses every other kind.
func (s *Store) prepare(ctx context.Context, body io.Reader, only string) (prepared, error) {
	f, size, err := s.spool(body)
	if err != nil {
		return prepared{}, err
	}
	done := func() {
		f.Close()
		os.Remove(f.Name())
	}
	p, err := s.check(ctx, f, size, only)
	if err != nil {
		done()
		return prepared{}, err
	}
	p.done = done
	return p, nil
}

// check is prepare's work on the spooled file f of size bytes.
func (s *Store) check(ctx context.Context, f *os.File, size int64, only string) (prepared, error) {
	var head [4096]byte
	n, err := f.ReadAt(head[:], 0)
	if err != nil && err != io.EOF {
		return prepared{}, fmt.Errorf("media: read upload: %w", err)
	}
	kind, mime, err := detect(head[:n])
	if err != nil {
		return prepared{}, err
	}
	if only != "" && kind != only {
		return prepared{}, ErrUnsupported
	}
	it := Item{Kind: kind, MIME: mime}

	// out is the bytes to keep; nil keeps the upload as it is.
	var out []byte
	switch kind {
	case KindImage:
		out, it.Width, it.Height, it.Color, err = s.processImage(ctx, f, mime)
	case KindGIF:
		it.Width, it.Height, it.Color, err = s.processGIF(ctx, f)
	case KindSVG:
		out, it.Width, it.Height, err = s.processSVG(ctx, f, size)
	case KindVideo:
		err = scrubMP4(f, size)
	case KindPDF:
		it.Pages, err = s.processPDF(ctx, f, size)
	}
	if err != nil {
		return prepared{}, err
	}

	body := func() io.Reader { return bytes.NewReader(out) }
	if out == nil {
		body = func() io.Reader { return io.NewSectionReader(f, 0, size) }
		it.Size = size
	} else {
		it.Size = int64(len(out))
	}
	sum := sha256.New()
	if _, err := io.Copy(sum, body()); err != nil {
		return prepared{}, fmt.Errorf("media: hash upload: %w", err)
	}
	it.SHA256 = hex.EncodeToString(sum.Sum(nil))
	return prepared{it: it, body: body}, nil
}

// createUnique stores it unless the site has its bytes live: then it answers *DuplicateError, or, for a
// copy, takes the next copy number (create takes it under a row lock, so copies at once do not collide). A unique
// violation means another upload of the same bytes won a race meanwhile, so the check runs again.
func (s *Store) createUnique(ctx context.Context, it Item, asCopy bool, body func() io.Reader) (Item, error) {
	for range 5 {
		existing, maxCopy, err := s.liveSame(ctx, it.SiteID, it.SHA256)
		if err != nil {
			return Item{}, err
		}
		it.CopyN = 0
		if existing.ID != 0 {
			if !asCopy {
				return Item{}, &DuplicateError{Existing: existing}
			}
			it.CopyN = maxCopy + 1
		}
		if s.beforeCreate != nil {
			s.beforeCreate()
		}
		try := it
		err = s.create(ctx, &try, body(), asCopy)
		if errors.Is(err, ErrDuplicate) {
			continue
		}
		return try, err
	}
	return Item{}, fmt.Errorf("media: store %s: too many concurrent uploads of the same bytes", it.SHA256)
}

// liveSame returns the site's live file with the sha256 and the lowest copy number (zero ID: none) and the
// highest copy number in use.
func (s *Store) liveSame(ctx context.Context, siteID int64, sha string) (Item, int, error) {
	var pid sql.NullString
	var maxCopy int
	err := s.db.QueryRowContext(ctx, `SELECT (SELECT pid FROM core_media WHERE site_id = ? AND sha256 = ? AND trashed_at IS NULL
		ORDER BY copy_n LIMIT 1), COALESCE(MAX(copy_n), 0) FROM core_media WHERE site_id = ? AND sha256 = ? AND trashed_at IS NULL`,
		siteID, sha, siteID, sha).Scan(&pid, &maxCopy)
	if err != nil {
		return Item{}, 0, fmt.Errorf("media: find duplicate: %w", err)
	}
	if !pid.Valid {
		return Item{}, 0, nil
	}
	it, err := s.Get(ctx, siteID, pid.String)
	return it, maxCopy, err
}

// spool copies body into a temp file, refusing more than MaxSize bytes. The caller closes and removes it.
func (s *Store) spool(body io.Reader) (*os.File, int64, error) {
	f, err := os.CreateTemp(s.tmpDir, "openholm-upload-*")
	if err != nil {
		return nil, 0, fmt.Errorf("media: temp file: %w", err)
	}
	n, err := io.Copy(f, io.LimitReader(body, MaxSize+1))
	if err == nil && n > MaxSize {
		err = ErrTooLarge
	}
	if err != nil {
		f.Close()
		os.Remove(f.Name())
		if !errors.Is(err, ErrTooLarge) {
			err = fmt.Errorf("media: read upload: %w", err)
		}
		return nil, 0, err
	}
	return f, n, nil
}

// readAll reads the whole spooled upload.
func readAll(f *os.File, size int64) ([]byte, error) {
	b := make([]byte, size)
	if _, err := f.ReadAt(b, 0); err != nil && err != io.EOF {
		return nil, fmt.Errorf("media: read upload: %w", err)
	}
	return b, nil
}

// displayName is the uploaded name made safe to show (cleanName); "file" when nothing is left. Path parts stay:
// the URL and the storage key use SafeName.
func displayName(name string) string {
	if name = cleanName(name); name == "" {
		return "file"
	}
	return name
}

// cleanName is a name made safe to show: valid UTF-8, composed (NFC), without control and bidi override
// characters, trimmed, at most 255 characters.
func cleanName(name string) string {
	name = norm.NFC.String(strings.ToValidUTF8(name, ""))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > maxDisplayName {
		name = strings.TrimSpace(string([]rune(name)[:maxDisplayName]))
	}
	return name
}
