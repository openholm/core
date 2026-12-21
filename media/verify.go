package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"openholm.com/core/media/storage"
)

// VerifyProblem is a file whose original is not as its row says.
type VerifyProblem struct{ PID, Key, Problem string }

// badOriginal is a file whose original has the problem why.
type badOriginal struct {
	f   original
	why error
}

func (b badOriginal) problem() VerifyProblem {
	p := VerifyProblem{PID: b.f.pid, Key: b.f.key, Problem: problemOf(b.why)}
	if errors.Is(b.why, storage.ErrNotFound) {
		p.Problem = "missing"
	}
	if b.f.trashed {
		p.Problem += " (the file is in the trash)"
	}
	return p
}

// Verify checks that the storage holds every file's original, those in the trash too, with the row's size and SHA-256
// (quick: only the size, which reads no bytes). It writes nothing and may run while the server does: a file that
// changed meanwhile is checked again as it is now, one deleted meanwhile does not count. checked is how many files were
// looked at; when err is not nil, a storage that does not answer or a cancelled ctx ended it before the rest.
func (s *Store) Verify(ctx context.Context, quick bool) (problems []VerifyProblem, checked int, err error) {
	bad, checked, err := s.badOriginals(ctx, quick)
	for _, b := range bad {
		problems = append(problems, b.problem())
	}
	if err != nil {
		err = fmt.Errorf("media: verify: %w", err)
	}
	return problems, checked, err
}

// badOriginals is Verify's work.
func (s *Store) badOriginals(ctx context.Context, quick bool) (bad []badOriginal, checked int, err error) {
	files, err := originals(ctx, s.db)
	if err != nil {
		return nil, 0, err
	}
	inRow := 0
	for _, f := range files {
		f, there, why, err := s.verifyFile(ctx, f, quick)
		if err == nil && why != nil {
			err = ctx.Err()
		}
		if err != nil {
			return bad, checked, err
		}
		if !there {
			continue
		}
		checked++
		if why == nil {
			inRow = 0
			continue
		}
		bad = append(bad, badOriginal{f, why})
		if wrongObject(why) {
			inRow = 0
		} else if inRow++; inRow == storageFailures {
			return bad, checked, fmt.Errorf("the storage failed for %d files in a row: %w", inRow, why)
		}
	}
	return bad, checked, nil
}

// verifyFile checks one file. A row that changed meanwhile is checked again, as now. there is false for a row that
// went; bad is what is wrong with the object; err is the database's.
func (s *Store) verifyFile(ctx context.Context, f original, quick bool) (now original, there bool, bad, err error) {
	for {
		bad = withFileTimeout(ctx, s.fileTimeout, func(ctx context.Context) error {
			if !quick {
				return checkObject(ctx, s.drv, f.key, f)
			}
			n, err := s.drv.Stat(ctx, f.key)
			if err == nil && n != f.size {
				err = wrongSize(n, f)
			}
			return err
		})
		if bad == nil || ctx.Err() != nil {
			return f, true, bad, nil
		}
		now, there, err := s.reread(ctx, f)
		if err != nil || !there {
			return f, there, nil, err
		}
		if now == f {
			return f, true, bad, nil
		}
		f = now
	}
}

// reread is the row of f as it is now; there is false when it went.
func (s *Store) reread(ctx context.Context, f original) (now original, there bool, err error) {
	now, err = scanOriginal(s.db.QueryRowContext(ctx, `SELECT `+originalColumns+` FROM core_media WHERE id = ?`, f.id))
	if errors.Is(err, sql.ErrNoRows) {
		return f, false, nil
	}
	return now, true, err
}
