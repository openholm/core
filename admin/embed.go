// Package admin serves the embedded admin SPA.
package admin

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embedded embed.FS

// distFS is the SPA build; tests swap it.
var distFS fs.FS = mustSub(embedded, "dist")

func mustSub(f fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(f, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
