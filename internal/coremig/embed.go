// Package coremig embeds the core's own migrations.
package coremig

import (
	"embed"
	"io/fs"
)

//go:embed sqlite/*.sql postgres/*.sql
var files embed.FS

// FS holds the core's goose SQL files per dialect, in sqlite/ and postgres/ (see migrate.Set).
var FS fs.FS = files
