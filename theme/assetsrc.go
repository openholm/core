package theme

import "strings"

// AssetSource is the path under assets/ of a theme file given by its URL: the fingerprinted one asset returns
// (/_assets/images/hero.1a2b3c4d5e.png) or the plain one of a theme whose assets are not built
// (/_assets/images/hero.png). ok is false for any other URL.
func (t *Theme) AssetSource(url string) (string, bool) {
	if !strings.HasPrefix(url, assetPrefix) {
		return "", false
	}
	if b := t.assets.Load(); b != nil {
		for p, a := range b.files {
			if a.URL == url {
				return p, true
			}
		}
	}
	p := cleanAssetPath(strings.TrimPrefix(url, assetPrefix))
	return p, p != "" && p != "."
}
