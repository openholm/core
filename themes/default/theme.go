// Package defaulttheme is the core's theme "default": plain and fast, and in every installation, also one
// without a theme of its own. A theme of the build with id "default" takes its place.
//
// Every module it works with is optional: a template that calls a module's funcs lives in modules/<module>/,
// which is parsed only when the module is in the build, and is reached through
// {{ if .ModuleOn "<module>" }}{{ include "<name>" . }}{{ end }}. Without modules the site shows the template
// "empty" at / and the 404 page elsewhere.
package defaulttheme

import (
	"embed"

	"openholm.com/core/module"
	"openholm.com/core/themekit"
)

//go:embed *
var files embed.FS

// New returns the theme.
func New() module.Theme { return themekit.New(files, nil) }
