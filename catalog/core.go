package catalog

import _ "embed"

// CoreDoc is the core's own ai.md, in the module format: what every installation has without any module.
//
//go:embed core.ai.md
var CoreDoc []byte
