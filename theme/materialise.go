package theme

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Materialise copies fsys into <cacheDir>/themesrc/<sha8 of contents>/<id>/ and returns that dir. A dir that
// is already there is used as it is, so the same files are copied once; changed files get a new dir. The copy
// is written beside and renamed into place, so a crash never leaves a half-copied theme behind.
// The loader and the asset pipeline read real files: this is how an embedded theme reaches them.
func Materialise(fsys fs.FS, id, cacheDir string) (string, error) {
	if !SlotName.MatchString(id) {
		return "", fmt.Errorf("materialise theme: bad id %q", id)
	}
	sum, err := hashFS(fsys)
	if err != nil {
		return "", fmt.Errorf("materialise theme %q: %w", id, err)
	}
	parent := filepath.Join(cacheDir, "themesrc", sum)
	dir := filepath.Join(parent, id)
	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		return dir, nil
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(parent, "."+id+"-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp) // a no-op once renamed
	if err := copyFS(fsys, tmp); err != nil {
		return "", fmt.Errorf("materialise theme %q: %w", id, err)
	}
	if err := os.Rename(tmp, dir); err != nil {
		// Another process may have put the same files there first.
		if st, serr := os.Stat(dir); serr == nil && st.IsDir() {
			return dir, nil
		}
		return "", err
	}
	return dir, nil
}

// hashFS is the first 8 hex digits of a SHA-256 over every file's path and contents, in walk (lexical) order.
func hashFS(fsys fs.FS) (string, error) {
	h := sha256.New()
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(body)))
		h.Write([]byte(p))
		h.Write([]byte{0})
		h.Write(n[:])
		h.Write(body)
		return nil
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil))[:8], nil
}

// copyFS writes every file of fsys under dst.
func copyFS(fsys fs.FS, dst string) error {
	return fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dst, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		body, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, body, 0o644)
	})
}
