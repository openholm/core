package media

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// restoreTries is how often RestoreFromTar starts over with a file that changes while its bytes are put.
const restoreTries = 3

// RestoreFromTar puts back the originals that the storage lacks or holds wrong, those of the trash too, from the tar
// r: the entries of WriteTar, or any tar with the files' bytes. An entry belongs to the rows with its size and SHA-256;
// its name means nothing. An original that is fine is not written, an entry no row needs is skipped. restored is how
// many files were put back and read back well, stillMissing lists the files whose original is not right at the end.
//
// A live file's bytes come under its key. In a bucket the bytes of a trashed file never come under a public key: one
// trashed without its original gets a trash key, and one whose original is there is hidden (HideTrashed). The server may
// run: a row is read again right before and right after its bytes are put.
//
// err is a tar that cannot be read to its end (the entries before that were put back), a storage that fails for several
// files in a row, the database or a cancelled ctx.
func (s *Store) RestoreFromTar(ctx context.Context, r io.Reader) (restored int, stillMissing []VerifyProblem, err error) {
	bad, _, err := s.badOriginals(ctx, false)
	p := &repair{s: s}
	for _, b := range bad {
		p.files = append(p.files, &repairFile{badOriginal: b})
	}
	if err == nil {
		err = p.run(ctx, r)
	}
	// After a tar that could not be read to its end too: the storage and the database still answer.
	stopped := err != nil && !errors.Is(err, errTar)
	var public []VerifyProblem
	if !stopped {
		var herr error
		public, herr = s.HideTrashed(ctx)
		stopped = herr != nil
		err = errors.Join(err, herr)
	}
	missing, lerr := p.left(ctx, stopped)
	for _, f := range public {
		if !slices.ContainsFunc(missing, func(m VerifyProblem) bool { return m.PID == f.PID }) {
			missing = append(missing, f)
		}
	}
	if err == nil {
		err = lerr
	}
	if err != nil {
		err = fmt.Errorf("media: restore: %w", err)
	}
	return p.restored, missing, err
}

// errTar is a tar that cannot be read.
var errTar = errors.New("the tar is cut off or is none")

// repair is a run of RestoreFromTar.
type repair struct {
	s        *Store
	files    []*repairFile
	restored int
	inRow    int // files in a row the storage failed for
}

// repairFile is a file to put back, as its row was last read. done: there is nothing to do any more.
type repairFile struct {
	badOriginal
	done    bool
	failed  error // why its bytes could not be put back
	exposed bool  // its original came under its public key while it was trashed, and could not be moved
}

// run reads the tar and puts back what it can.
func (p *repair) run(ctx context.Context, r io.Reader) error {
	end := &zeroTail{ctx: ctx, r: r}
	tr := tar.NewReader(end)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next() // skips what is left of the entry before, without expanding it
		if errors.Is(err, io.EOF) && end.zeros >= tarBlock {
			// The sender may have more to write (tar fills its last record): let it end.
			_, _ = io.Copy(io.Discard, end)
			return ctx.Err()
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return fmt.Errorf("%w: %w", errTar, noEOF(err))
		}
		end.entry(h)
		if h.Typeflag == tar.TypeReg && p.wants(h.Size) {
			if err := p.entry(ctx, tr, h.Size); err != nil {
				return err
			}
		}
	}
}

// noEOF is err with a name for an end that comes too early.
func noEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// tarBlock is the unit of a tar; two of them, zeros, end it.
const tarBlock = 512

// zeroTail counts the zero bytes after the entry read last. A tar.Reader gives the same EOF for a tar with its end block
// and for one cut off between two entries: only the first has a block of zeros there. Its reads end with ctx.
type zeroTail struct {
	ctx   context.Context
	r     io.Reader
	at    int64 // bytes read
	end   int64 // of the entry's body, filled up to a block
	zeros int   // read last, after end
}

// entry notes the entry whose header was just read. Of a sparse one, whose size in the tar is not its header's, the
// body's own zeros may count.
func (z *zeroTail) entry(h *tar.Header) {
	z.end, z.zeros = z.at, 0
	sparse := h.Typeflag == tar.TypeGNUSparse
	for k := range h.PAXRecords {
		sparse = sparse || strings.HasPrefix(k, "GNU.sparse.")
	}
	if !sparse && !headerOnly(h.Typeflag) {
		z.end += (h.Size + tarBlock - 1) / tarBlock * tarBlock
	}
}

// headerOnly reports whether entries of the type have no body whatever their size says.
func headerOnly(flag byte) bool {
	return slices.Contains([]byte{tar.TypeLink, tar.TypeSymlink, tar.TypeChar, tar.TypeBlock, tar.TypeDir, tar.TypeFifo}, flag)
}

func (z *zeroTail) Read(p []byte) (int, error) {
	if err := z.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := z.r.Read(p)
	tail := p[:n]
	if body := z.end - z.at; body > 0 {
		tail = tail[min(body, int64(n)):]
	}
	for _, c := range tail {
		if c == 0 {
			z.zeros++
		} else {
			z.zeros = 0
		}
	}
	z.at += int64(n)
	return n, err
}

// wants reports whether a file of size bytes is still to be put back.
func (p *repair) wants(size int64) bool {
	if size > MaxSize {
		return false
	}
	for _, f := range p.files {
		if !f.done && f.f.size == size {
			return true
		}
	}
	return false
}

// entry reads an entry of size bytes and puts it back for every row it belongs to.
func (p *repair) entry(ctx context.Context, r io.Reader, size int64) error {
	body, err := os.CreateTemp(p.s.tmpDir, "openholm-restore-*")
	if err != nil {
		return err
	}
	defer func() {
		body.Close()
		os.Remove(body.Name())
	}()
	var local error
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(localWriter{body, &local}, sum), io.LimitReader(r, size))
	if local != nil {
		return local
	}
	if err == nil && n != size {
		err = io.ErrUnexpectedEOF
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%w: %w", errTar, noEOF(err))
	}
	hash := hex.EncodeToString(sum.Sum(nil))
	for _, f := range p.files {
		if f.done || f.f.sha256 != hash || f.f.size != size {
			continue
		}
		if err := p.file(ctx, f, body, hash); err != nil {
			return err
		}
	}
	return nil
}

// file puts body, whose SHA-256 is hash, back for f. A failure of the storage is f's; err ends the run.
func (p *repair) file(ctx context.Context, f *repairFile, body *os.File, hash string) error {
	for range restoreTries {
		now, there, why, err := p.look(ctx, f.f)
		if err == nil && why != nil {
			err = ctx.Err()
		}
		if err != nil {
			return err
		}
		f.f, f.why = now, why
		f.exposed = why == nil && p.s.hides(now)
		if !there || why == nil { // deleted or put right meanwhile
			f.done = !f.exposed // else HideTrashed has it
			return nil
		}
		if !wrongObject(why) {
			return p.fail(ctx, f, why)
		}
		if now.sha256 != hash {
			return nil // replaced meanwhile
		}
		changed, err := p.put(ctx, f, now, body)
		if err != nil {
			return p.fail(ctx, f, err)
		}
		if !changed {
			f.done, f.failed = true, nil
			p.restored++
			p.inRow = 0
			return nil
		}
	}
	return p.fail(ctx, f, ErrChanged)
}

// look checks a file as its row is now: what an earlier look left under a key the row had is not its original.
func (p *repair) look(ctx context.Context, f original) (now original, there bool, why, err error) {
	now, there, err = p.s.reread(ctx, f)
	if err != nil || !there {
		return now, there, nil, err
	}
	return p.s.verifyFile(ctx, now, false)
}

// fail notes why f was not put back; it is an error when the run is to end.
func (p *repair) fail(ctx context.Context, f *repairFile, err error) error {
	f.failed = err
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, errRow):
		return err
	case wrongObject(err), errors.Is(err, ErrChanged):
		p.inRow = 0
		return nil
	}
	if p.inRow++; p.inRow == storageFailures {
		return fmt.Errorf("the storage failed for %d files in a row: %w", p.inRow, err)
	}
	return nil
}

// put stores body as the original of now, the row of f. changed: the row was another one by then, and what was put for
// it is gone or queued for deletion. A failure of the database is errRow.
func (p *repair) put(ctx context.Context, f *repairFile, now original, body *os.File) (changed bool, err error) {
	if p.s.hides(now) {
		return p.putHidden(ctx, now, body)
	}
	perr := p.store(ctx, now.key, now, body)
	// Also after a failure, which may have stored the bytes, and after the end of ctx: they must not stay public for a
	// file that was trashed meanwhile.
	sctx := context.WithoutCancel(ctx)
	cur, there, err := p.s.reread(sctx, now)
	if err != nil {
		return false, fmt.Errorf("%w: %w", errRow, err)
	}
	if !there || cur.key != now.key {
		if err := p.dropUnnamed(sctx, now.key); err != nil {
			return false, err
		}
		return true, perr
	}
	if p.s.hides(cur) {
		changed, err := p.putHidden(sctx, cur, body)
		if err != nil { // the bytes may be there even when they did not read back
			f.f, f.exposed = cur, true
		}
		return changed, err
	}
	return false, perr
}

// putHidden stores body under a trash key and gives it to the row now. What the old key holds, if anything, is queued
// for deletion.
func (p *repair) putHidden(ctx context.Context, now original, body *os.File) (changed bool, err error) {
	random, err := randomKey()
	if err != nil {
		return false, err
	}
	key := trashPrefix + random
	if err := p.store(ctx, key, now, body); err != nil {
		p.s.discard(ctx, key) // a failed Put may have stored it
		return false, err
	}
	err = rekeyTrashed(ctx, p.s.db, now.id, now.key, key, p.s.now())
	if errors.Is(err, ErrChanged) {
		p.s.discard(ctx, key)
		return true, nil
	}
	if err != nil {
		p.s.discard(ctx, key)
		return false, fmt.Errorf("%w: %w", errRow, err)
	}
	p.s.queuedSome()
	return false, nil
}

// store puts body under key and reads it back.
func (p *repair) store(ctx context.Context, key string, f original, body *os.File) error {
	return withFileTimeout(ctx, p.s.fileTimeout, func(ctx context.Context) error {
		if _, err := body.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := p.s.drv.Put(ctx, key, body, f.size, putOptions(f, key)); err != nil {
			return err
		}
		return checkObject(ctx, p.s.drv, key, f)
	})
}

// dropUnnamed deletes, or queues, the object just put under a key its row left, unless a row names the key.
func (p *repair) dropUnnamed(ctx context.Context, key string) error {
	var named bool
	if err := p.s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM core_media WHERE storage_key = ?)`, key).Scan(&named); err != nil {
		return fmt.Errorf("%w: %w", errRow, err)
	}
	if !named {
		p.s.discard(ctx, key)
	}
	return nil
}

// left lists the files that are not right, as they are now; stopped: as they were last seen.
func (p *repair) left(ctx context.Context, stopped bool) (out []VerifyProblem, err error) {
	inRow := 0
	for _, f := range p.files {
		if f.done {
			continue
		}
		if !stopped {
			now, there, why, err := p.look(ctx, f.f)
			switch {
			case err != nil:
				return out, err
			case why != nil && ctx.Err() != nil:
				stopped = true
			case !there || why == nil && !p.s.hides(now):
				continue
			case why == nil || wrongObject(why):
				f.f, f.why, f.exposed = now, why, why == nil
			default: // not known: it may still be exposed
				f.f, f.why = now, why
				f.exposed = f.exposed && p.s.hides(now)
			}
			if why == nil || wrongObject(why) {
				inRow = 0
			} else if inRow++; inRow == storageFailures {
				stopped = true
			}
		}
		out = append(out, f.problem())
	}
	if stopped && ctx.Err() != nil {
		err = ctx.Err()
	}
	return out, err
}

func (f *repairFile) problem() VerifyProblem {
	if f.exposed {
		return stillPublic(f.f, f.failed)
	}
	p := f.badOriginal.problem()
	if f.failed != nil && problemOf(f.failed) != problemOf(f.why) {
		p.Problem += "; not put back: " + problemOf(f.failed)
	}
	return p
}
