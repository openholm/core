package settings

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"openholm.com/core/brand"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

// telegramChatRe matches a numeric Telegram chat id (negative for groups) or a channel's @name.
var telegramChatRe = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{3,31})$`)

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

// BrandingGroup is the installation-wide admin appearance; SiteBrandingGroup is the per-site override of it.
const (
	BrandingGroup     = "branding"
	SiteBrandingGroup = "site_branding"
)

const brandNote = saveNote + " Takes effect after a reload."

// tooDark is the refusal for a dark-theme accent that cannot be read on the dark backgrounds.
const tooDark = "This colour is too dark for the dark theme: it needs 4.5:1 against the background"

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
						"minimum": 0, "maximum": 50, "default": 5},
					"telegramChatId": {"type": "string", "title": "Editorial Telegram chat",
						"description": "Telegram chat id or @channel for ready-to-publish notices. Needs the installation's Telegram bot.",
						"default": "", "maxLength": 64, "x-openholm-widget": "line"}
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
						"description": "The theme shows them in this order.",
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
		{
			ID: BrandingGroup, Label: "Admin appearance", Scope: module.ScopeInstallation, Owner: true,
			Section: module.SectionWorkspace, Order: 50,
			Schema: json.RawMessage(`{
				"type": "object", "title": "Admin appearance", "description": "` + brandNote + `",
				"additionalProperties": false,
				"properties": {
					"name": {"type": "string", "title": "Product name", "default": "", "maxLength": 40,
						"description": "Shown in the admin instead of Openholm. Leave empty to keep Openholm."},
					"logo": ` + brandImageField("Logo", "Shown next to the name in the admin, and in the dark theme too when there is no dark logo.", brand.MaxLogo, brand.LogoTypes, 256) + `,
					"logoDark": ` + brandImageField("Logo for the dark theme", "Optional. Used in the dark theme instead of the logo.", brand.MaxLogo, brand.LogoTypes, 256) + `,
					"logoHasName": {"type": "boolean", "title": "The logo already shows the name", "default": false,
						"description": "Hides the name text next to the logo."},
					"favicon": ` + brandImageField("Favicon", "The small square image in the browser tab.", brand.MaxFavicon, brand.FaviconTypes, 64) + `,
					"accent": ` + colourField("Accent colour", "The brand colour of the admin. Both themes are derived from it; a shade that is hard to read is adjusted for each theme.", true) + `,
					"accentDark": ` + colourField("Accent colour for the dark theme", "Optional. Used as given, so it must be readable on the dark backgrounds.", false) + `,
					"signInNote": {"type": "string", "title": "Sign-in note", "default": "", "maxLength": 200,
						"description": "A short plain-text line on the sign-in screen."}
				}
			}`),
		},
		{
			ID: SiteBrandingGroup, Label: "Admin appearance", Owner: true, Section: module.SectionSiteLook, Order: 30,
			Schema: json.RawMessage(`{
				"type": "object", "title": "Admin appearance", "description": "Overrides the installation's for this site; what is left empty falls back to it. ` + brandNote + `",
				"additionalProperties": false,
				"properties": {
					"logo": ` + siteImageField("Logo") + `,
					"logoDark": ` + siteImageField("Logo for the dark theme") + `,
					"logoHasName": {"type": "boolean", "title": "The logo already shows the name", "default": false,
						"description": "Hides the name text next to the logo."},
					"accent": ` + colourField("Accent colour", "The brand colour of the admin on this site. Both themes are derived from it.", true) + `,
					"accentDark": ` + colourField("Accent colour for the dark theme", "Optional. Used as given, so it must be readable on the dark backgrounds.", false) + `
				}
			}`),
		},
	}
}

// brandImageField is the schema of an installation brand image: a data URL kept in the setting itself, so the
// sign-in screen can show it before anyone is known. The widget downsizes a raster to maxSide px before saving.
func brandImageField(title, description string, maxBytes int, types []string, maxSide int) string {
	mimes, _ := json.Marshal(types)
	return fmt.Sprintf(`{"type": "object", "title": %q, "description": %q,
		"x-openholm-widget": "image-file", "x-openholm-image": {"maxBytes": %d, "types": %s, "maxSide": %d},
		"additionalProperties": false, "required": ["data"],
		"properties": {"data": {"type": "string", "maxLength": 140000}}}`, title, description, maxBytes, mimes, maxSide)
}

// colourField is the schema of a #rrggbb colour, empty when not set. The pattern is the guard: a malformed
// value would read as unset in brand.Derive. derive marks the field the admin shows the derived swatches under.
func colourField(title, description string, derive bool) string {
	extra := ""
	if derive {
		extra = `, "x-openholm-derive": true`
	}
	return fmt.Sprintf(`{"type": "string", "title": %q, "description": %q, "default": "",
		"pattern": "^$|^#[0-9a-fA-F]{6}$", "x-openholm-widget": "color"%s}`, title, description, extra)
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
	generalID:         checkGeneral,
	BrandingGroup:     checkBranding,
	SiteBrandingGroup: checkSiteBranding,
}

// checkBranding is what the schema cannot say about the installation's appearance: the images are real and
// small enough, and the dark accent is readable.
func checkBranding(v map[string]any) []module.FieldError {
	var errs []module.FieldError
	for _, f := range []struct {
		key   string
		max   int
		types []string
	}{{"logo", brand.MaxLogo, brand.LogoTypes}, {"logoDark", brand.MaxLogo, brand.LogoTypes}, {"favicon", brand.MaxFavicon, brand.FaviconTypes}} {
		if img, ok := v[f.key]; ok {
			if msg := brand.CheckImage(img, f.max, f.types); msg != "" {
				errs = append(errs, module.FieldError{Pointer: "/" + f.key, Message: msg})
			}
		}
	}
	return append(errs, checkAccentDark(v)...)
}

// checkSiteBranding differs only in the logos: they are library files, which the media check covers.
func checkSiteBranding(v map[string]any) []module.FieldError { return checkAccentDark(v) }

// checkAccentDark refuses a dark accent that fails contrast as given; accent itself is adjusted, never refused.
func checkAccentDark(v map[string]any) []module.FieldError {
	if c, _ := v["accentDark"].(string); c != "" && !brand.PassesDark(c) {
		return []module.FieldError{{Pointer: "/accentDark", Message: tooDark}}
	}
	return nil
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
	if id, ok := v["telegramChatId"].(string); ok {
		if id = strings.TrimSpace(id); id != "" && !telegramChatRe.MatchString(id) {
			errs = append(errs, module.FieldError{
				Pointer: "/telegramChatId",
				Message: "Enter a chat id (a number) or a channel name starting with @",
			})
		}
	}
	return errs
}
