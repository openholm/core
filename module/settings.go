package module

import "encoding/json"

// Settings scopes: a "site" group has one value per site, an "installation" group one for the whole install.
const (
	ScopeSite         = "site"
	ScopeInstallation = "installation"
)

// SettingsGroup is a set of settings with one JSON Schema; the admin renders it with a schema form and the
// core validates it on save. Settings are saved live: no drafts, no versions.
type SettingsGroup struct {
	ID    string // ^[a-z][a-z0-9_]*$; the key prefix of templates' Setting ("general.timeZone")
	Label string // English label of the group
	Scope string // ScopeSite | ScopeInstallation; empty means ScopeSite
	// Perm is the permission that lets a user edit the group; Owner restricts it to owners (Perm is then
	// ignored). With neither, nobody may edit it. An installation group must set Owner.
	Perm  string
	Owner bool
	// Schema is a JSON Schema (2020-12) of the group's value, an object. A property's "default" is the
	// value before the first save; "title" and "description" are the field's label and hint.
	Schema json.RawMessage
	// Section is the admin menu section of the group's item (SectionSiteGeneral ...); empty means SectionSiteGeneral
	// for a site group and SectionWorkspace for an installation group.
	Section string
	Order   int // ascending in the settings API and the admin, and within the section
	// Check is what the schema cannot say about the group's value (unique keys in a list, one date after another):
	// it runs on every save after the schema passed, from the admin, MCP and the CLI alike, and its errors refuse the
	// save as a ValidationError. v is the whole value as decoded for the schema check: numbers arrive as
	// json.Number. Nil checks nothing.
	Check func(v map[string]any) []FieldError
}
