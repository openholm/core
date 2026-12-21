package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

// LocalFiles is a Local directory for a command that deletes from it: it lists what is there, and reads and deletes
// plain files only, following no symbolic link below the directory. It stores nothing.
type LocalFiles struct{ dir string }

// NewLocalFiles returns a LocalFiles over dir, which need not exist.
func NewLocalFiles(dir string) *LocalFiles { return &LocalFiles{dir: dir} }

// Put always fails.
func (l *LocalFiles) Put(context.Context, string, io.Reader, int64, PutOptions) error {
	return errors.New("storage: these files are read and deleted only")
}

// List calls fn for everything under the directory that is not a directory, in path order: links too, which Open and
// Delete refuse. A missing directory has nothing.
func (l *LocalFiles) List(ctx context.Context, fn func(Object) error) error {
	root, err := os.OpenRoot(l.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}
	defer root.Close()
	// WalkDir goes into no link. fn's error is returned as it is.
	var stop error
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil {
			err = ctx.Err()
		}
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil // gone meanwhile
		}
		if err != nil {
			return err
		}
		stop = fn(Object{Key: p, Size: info.Size(), Modified: info.ModTime()})
		return stop
	})
	if err == nil || stop != nil || ctx.Err() != nil {
		return errors.Join(stop, ctx.Err())
	}
	return fmt.Errorf("storage: %w", err)
}

// plain runs f on the directory once key is seen to be a plain file in it, with no link on the way.
func (l *LocalFiles) plain(key string, f func(*os.Root, fs.FileInfo) error) error {
	if err := checkKey(key); err != nil {
		return err
	}
	root, err := os.OpenRoot(l.dir)
	if err == nil {
		defer root.Close()
	}
	var info fs.FileInfo
	parts := strings.Split(key, "/")
	for i := 0; i < len(parts) && err == nil; i++ {
		if info, err = root.Lstat(path.Join(parts[:i+1]...)); err != nil {
			break
		}
		if last := i == len(parts)-1; last && !info.Mode().IsRegular() || !last && !info.IsDir() {
			return fmt.Errorf("storage: %s is not a plain file", key)
		}
	}
	if err == nil {
		err = f(root, info)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrNotFound, key)
	}
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}
	return nil
}

func (l *LocalFiles) Open(_ context.Context, key string) (r io.ReadSeekCloser, err error) {
	err = l.plain(key, func(root *os.Root, _ fs.FileInfo) error {
		f, err := root.Open(key)
		if err == nil {
			r = f
		}
		return err
	})
	return r, err
}

func (l *LocalFiles) Delete(_ context.Context, key string) error {
	err := l.plain(key, func(root *os.Root, _ fs.FileInfo) error { return root.Remove(key) })
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func (l *LocalFiles) Stat(_ context.Context, key string) (size int64, err error) {
	err = l.plain(key, func(_ *os.Root, info fs.FileInfo) error {
		size = info.Size()
		return nil
	})
	return size, err
}
