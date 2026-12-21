package theme

import "strings"

// SettingsKey is the group name templates read the active theme's settings by: .Setting "theme.<field>".
const SettingsKey = "theme"

// SettingsGroupPrefix starts the id of every theme's settings group; modules may not use it.
const SettingsGroupPrefix = "theme_"

// SettingsGroup is the id of the settings group of theme id: "theme_" + id with "-" as "_". Values are kept per
// site and per theme, so a site switching away and back finds them again.
func SettingsGroup(id string) string {
	return SettingsGroupPrefix + strings.ReplaceAll(id, "-", "_")
}

// IsSettingsGroup reports whether group id is a theme's settings group.
func IsSettingsGroup(id string) bool { return strings.HasPrefix(id, SettingsGroupPrefix) }

// HasSettings reports whether the theme declares a settings schema.
func (m Manifest) HasSettings() bool {
	s := strings.TrimSpace(string(m.Settings))
	return s != "" && s != "null"
}
