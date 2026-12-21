package media

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func wantProblems(t *testing.T, s *Store, quick bool, checked int, want ...VerifyProblem) {
	t.Helper()
	got, n, err := s.Verify(context.Background(), quick)
	if err != nil || n != checked || !slices.Equal(got, want) {
		t.Errorf("quick %t: %q, %d checked, %v\nwant %q, %d", quick, got, n, err, want, checked)
	}
}

func TestVerify(t *testing.T) {
	for name, remote := range map[string]bool{"local": false, "bucket": true} {
		t.Run(name, func(t *testing.T) {
			s, b, local, bucket := migrateStore(t)
			d := local
			if remote {
				d = bucket
				s.drv = bucket
				s.SetRemote(testBase)
			}
			wantProblems(t, s, false, 0)
			addFile(t, s, 1, "good")
			wantProblems(t, s, false, 1)
			wantProblems(t, s, true, 1)

			size, hash, gone, lost := addFile(t, s, 1, "size"), addFile(t, s, 1, "hash"), addFile(t, s, 2, "gone"), addTrashed(t, s, 2, "lost")
			overwrite(t, d, size.StorageKey, "sizes")
			overwrite(t, d, hash.StorageKey, "HASH")
			for _, k := range []string{gone.StorageKey, lost.StorageKey} {
				if err := d.Driver.Delete(context.Background(), k); err != nil {
					t.Fatal(err)
				}
			}
			d.puts, d.deletes = nil, nil
			before := rowOf(t, b, size)
			wrongSize := VerifyProblem{size.PID, size.StorageKey, "stored file has another size: 5 bytes, the row says 4"}
			missing := []VerifyProblem{{gone.PID, gone.StorageKey, "missing"}, {lost.PID, lost.StorageKey, "missing (the file is in the trash)"}}
			wantProblems(t, s, true, 5, append([]VerifyProblem{wrongSize}, missing...)...)
			wantProblems(t, s, false, 5, append([]VerifyProblem{wrongSize, {hash.PID, hash.StorageKey, "stored file has another SHA-256 than the row"}}, missing...)...)
			wantRow(t, b, size, before)
			if len(d.puts)+len(d.deletes) > 0 {
				t.Errorf("wrote %q, deleted %q", d.puts, d.deletes)
			}
		})
	}
}

// The server runs meanwhile: a file trashed, or deleted for good, between the reading of the rows and its check is no
// problem.
func TestVerifyWhileFilesChange(t *testing.T) {
	ctx := context.Background()
	s, b, mem := newRemoteStore(t)
	moved, purged := addFile(t, s, 1, "moved"), addFile(t, s, 1, "purged")
	done := map[string]bool{}
	mem.Fail = func(op, key string) error {
		if op == "delete" || done[key] {
			return nil
		}
		switch key {
		case moved.StorageKey:
			done[key] = true
			if _, changed, err := s.Trash(ctx, 1, moved.PID); err != nil || !changed {
				t.Errorf("Trash = %t %v", changed, err)
			}
			wantDrain(t, s, 0)
		case purged.StorageKey:
			done[key] = true
			if _, err := b.Exec(`DELETE FROM core_media WHERE id = ?`, purged.ID); err != nil {
				t.Error(err)
			}
			if err := mem.Delete(ctx, key); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	wantProblems(t, s, false, 1)
	if len(done) != 2 {
		t.Errorf("changed %v", done)
	}
}

func TestVerifyStorageDown(t *testing.T) {
	s, _, mem := newRemoteStore(t)
	for _, body := range []string{"1", "2", "3", "4", "5"} {
		addFile(t, s, 1, body)
	}
	calls := 0
	mem.Fail = func(string, string) error { calls++; return errDown }
	got, n, err := s.Verify(context.Background(), false)
	if !errors.Is(err, errDown) || len(got) != 3 || n != 3 || calls != 3 {
		t.Errorf("%q, %d checked, %v after %d calls", got, n, err, calls)
	}

	ctx, cancel := context.WithCancel(context.Background())
	mem.Fail = func(string, string) error { cancel(); return nil }
	if got, n, err := s.Verify(ctx, true); !errors.Is(err, context.Canceled) || len(got) != 0 || n != 0 {
		t.Errorf("cancelled: %q, %d checked, %v", got, n, err)
	}
}

func TestVerifyStalled(t *testing.T) {
	for _, op := range []string{"open", "read", "stat"} {
		t.Run(op, func(t *testing.T) {
			s, _, local, _ := migrateStore(t)
			for _, body := range []string{"1", "2", "3", "4", "5"} {
				addFile(t, s, 1, body)
			}
			local.stall = func(o, _ string) bool { return o == op }
			s.fileTimeout = 30 * time.Millisecond
			start := time.Now()
			got, n, err := s.Verify(context.Background(), op == "stat")
			if !errors.Is(err, context.DeadlineExceeded) || len(got) != 3 || n != 3 {
				t.Fatalf("%q, %d checked, %v", got, n, err)
			}
			if !strings.Contains(got[0].Problem, "no end within 30ms") {
				t.Errorf("problem %q", got[0].Problem)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("took %s", d)
			}
		})
	}
}
