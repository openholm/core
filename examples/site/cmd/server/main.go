// Command server is a site built on Openholm: the modules and the theme it uses, compiled into one binary. Add a
// module here and to go.mod to have it; a theme of your own is a Go package of this repository (docs/start-a-site.md).
package main

import (
	"openholm.com/core/app"
	"openholm.com/core/module"
	"openholm.com/modules/blocks"
	"openholm.com/modules/content"
	"openholm.com/modules/forms"
	"openholm.com/modules/pages"
	"openholm.com/modules/seo"
	"openholm.com/themes/starter"
)

// modules lists the modules and themes of this build in registration order: a module comes after the ones it is
// given. The core's "default" theme is always there.
func modules() []module.Module {
	b := blocks.New()
	c := content.New(b)
	return []module.Module{b, c, pages.New(c), seo.New(c), forms.New(c), starter.New()}
}

func main() {
	app.Run(modules()...)
}
