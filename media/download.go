package media

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// WriteZip streams items' originals to w as a zip (the library's Download), each under its safe name; a name met
// before gets " (2)", " (3)"… before its extension. The files are stored, not compressed: most are already.
func (s *Store) WriteZip(ctx context.Context, w io.Writer, items []Item) error {
	zw := zip.NewWriter(w)
	used := map[string]bool{}
	for _, it := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := zipName(it.FileName(), used)
		f, err := s.Open(ctx, it)
		if err != nil {
			return fmt.Errorf("media zip: open %s: %w", it.PID, err)
		}
		hw, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: it.UpdatedAt.In(time.UTC)})
		if err == nil {
			_, err = io.Copy(hw, f)
		}
		f.Close()
		if err != nil {
			return fmt.Errorf("media zip: %s: %w", it.PID, err)
		}
	}
	return zw.Close()
}

// zipName is name, or name with " (n)" before its extension when used has it already; it records the result.
func zipName(name string, used map[string]bool) string {
	stem, ext := name, ""
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		stem, ext = name[:i], name[i:]
	}
	out := name
	for n := 2; used[strings.ToLower(out)]; n++ {
		out = stem + " (" + strconv.Itoa(n) + ")" + ext
	}
	used[strings.ToLower(out)] = true
	return out
}
