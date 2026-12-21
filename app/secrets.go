package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"openholm.com/core/secrets"
)

// previewKeyName is the secret that seals the share links of the preview store.
const previewKeyName = "preview.key"

// keyTimeout bounds a key lookup asked for without a context (the preview store's key func, a module's
// Registrar.Secret): their callers hold a mutex meanwhile, so a hung database must not hold it, and every request
// waiting on it, forever.
const keyTimeout = 5 * time.Second

// keyNow is secret for a caller without a context, bounded by keyTimeout.
func (a *App) keyNow(name string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), keyTimeout)
	defer cancel()
	return a.secret(ctx, name)
}

// fileKeys are the secrets that older releases kept as files in the data dir. db copy moves them into the database it
// copies (importFileKeys). The core names the forms module's key here instead of collecting the names modules ask
// for: a module asks only when it first needs a key, long after a copy would have to know.
var fileKeys = []string{previewKeyName, "forms.key"}

// secret returns the installation secret name from core_secrets: the file of that name in the data dir is imported
// when the table has none yet (package secrets).
func (a *App) secret(ctx context.Context, name string) ([]byte, error) {
	legacy := ""
	if a.cfg.DataDir != "" {
		legacy = filepath.Join(a.cfg.DataDir, name)
	}
	return secrets.Get(ctx, a.db, name, legacy, secrets.NewKey)
}

// importFileKeys stores the key files of the data dir that core_secrets holds no row for yet. A SQLite site that
// never started on a release with core_secrets has its keys only as files; db copy copies tables, so without this the
// copy would start with new keys and break the share links and open forms of the site. A name with no file is left
// alone: its module makes the key when it first needs one.
func (a *App) importFileKeys(ctx context.Context) error {
	if a.cfg.DataDir == "" {
		return nil
	}
	for _, name := range fileKeys {
		if _, err := os.Stat(filepath.Join(a.cfg.DataDir, name)); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return fmt.Errorf("db copy: %w", err)
		}
		if _, err := a.secret(ctx, name); err != nil {
			return fmt.Errorf("db copy: %w", err)
		}
	}
	return nil
}
