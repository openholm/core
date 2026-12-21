package settings

import (
	"encoding/json"
	"strings"
	"time"

	"openholm.com/core/module"
	"openholm.com/core/site"
)

// PermSettings is the permission that guards the core's site settings.
const PermSettings = "site.settings"

// GeneralGroup is the id of the core's General group, first in the admin's Settings.
const GeneralGroup = generalID

const (
	generalID = "general"
	// ContactID is the Contact and social group; its email is copied by modules (a new form notifies it).
	ContactID   = "contact"
	analyticsID = "analytics"
)

const saveNote = "Save makes changes live — settings have no drafts."

// coreGroups are the groups the core declares: General, Contact and social, Analytics (owner only).
func coreGroups() []module.SettingsGroup {
	return []module.SettingsGroup{
		{
			ID: generalID, Label: "General", Section: module.SectionSiteGeneral, Perm: PermSettings, Order: 10,
			Schema: json.RawMessage(`{
				"type": "object", "title": "General", "description": "` + saveNote + `",
				"additionalProperties": false,
				"properties": {
					"name": {"type": "string", "title": "Site name",
						"description": "Shown in the switcher, in browser tabs and wherever the theme uses it.",
						"minLength": 1, "maxLength": 100},
					"tagline": {"type": "object", "title": "Tagline · per language",
						"description": "Visitors see the tagline in their language. An empty one falls back to the default language.",
						"x-openholm-locales": true,
						"additionalProperties": {"type": "string", "maxLength": 200}, "default": {}},
					"timeZone": {"type": "string", "title": "Time zone",
						"description": "Dates on the site are shown in this zone, for example Europe/Kyiv.",
						"default": "UTC", "minLength": 1, "maxLength": 64, "x-openholm-widget": "timezone"},
					"logo": ` + siteImageField("Logo") + `,
					"icon": ` + siteImageField("Site icon") + `,
					"editorListItems": {"type": "integer", "title": "List items under a block card",
						"description": "How many items of a list the editor shows under a closed block card in Edit mode; the rest are counted (+ 7 more). 0 shows them all. Visitors never see this.",
						"minimum": 0, "maximum": 50, "default": 5}
				}
			}`),
		},
		{
			ID: ContactID, Label: "Contact and social", Section: module.SectionSiteGeneral, Perm: PermSettings, Order: 20,
			Schema: json.RawMessage(`{
				"type": "object", "title": "Contact and social", "description": "` + saveNote + `",
				"additionalProperties": false,
				"properties": {
					"email": {"type": "string", "title": "Contact e-mail", "default": "", "maxLength": 254,
						"description": "Shown on the website where the theme uses it.", "x-openholm-widget": "line",
						"pattern": "^$|^[^@\\s]+@[^@\\s]+\\.[^@\\s]+$"},
					"profiles": {"type": "array", "title": "Social links · in the order visitors see them",
						"description": "The theme shows them in this order. Drag to reorder.",
						"x-openholm-add": "Add a link",
						"default": [], "maxItems": 20,
						"items": {"type": "object", "additionalProperties": false, "required": ["label", "url"],
							"properties": {
								"label": {"type": "string", "title": "Label", "minLength": 1, "maxLength": 60},
								"url": {"type": "string", "title": "URL", "maxLength": 500, "pattern": "^https?://\\S+$"}
							}}}
				}
			}`),
		},
		{
			ID: analyticsID, Label: "Analytics", Section: module.SectionSiteSearch, Owner: true, Order: 30,
			Schema: json.RawMessage(`{
				"type": "object", "title": "Analytics", "description": "` + saveNote + `",
				"additionalProperties": false,
				"properties": {
					"snippet": {"type": "string", "title": "Analytics snippet",
						"description": "Added to the head of every public page; never to previews or error pages. Only owners can change it.",
						"default": "", "maxLength": 20000}
				}
			}`),
		},
	}
}

// siteImageField is the schema of the site logo and icon: media.Field({Types: image, svg; Title: title; Label:
// "From the media library · 512 × 512"}) written out, so settings never imports media (a test keeps them equal).
func siteImageField(title string) string {
	return `{"type": "object", "title": "` + title + `", "description": "From the media library · 512 × 512",
		"x-openholm-widget": "media", "x-openholm-media": {"types": ["image", "svg"], "pair": false},
		"additionalProperties": false, "required": ["id"],
		"properties": {
			"id": {"type": "string", "pattern": "^[0-9a-f]{12}$"},
			"alt": {"type": "string", "maxLength": 300}
		}}`
}

// coreChecks are what a schema cannot say about a core group.
var coreChecks = map[string]func(v map[string]any) []module.FieldError{
	generalID: checkGeneral,
}

func checkGeneral(v map[string]any) []module.FieldError {
	var errs []module.FieldError
	if n, ok := v["name"].(string); ok && strings.TrimSpace(n) == "" {
		errs = append(errs, module.FieldError{Pointer: "/name", Message: "name is required"})
	}
	if tz, ok := v["timeZone"].(string); ok {
		if _, err := time.LoadLocation(tz); err != nil || tz == "Local" {
			errs = append(errs, module.FieldError{Pointer: "/timeZone", Message: "not an IANA time zone, for example Europe/Kyiv"})
		}
	}
	tags, _ := v["tagline"].(map[string]any)
	for code := range tags {
		if err := site.CheckLocale(code); err != nil {
			errs = append(errs, module.FieldError{Pointer: "/tagline/" + code, Message: "not a language code"})
		}
	}
	return errs
}
