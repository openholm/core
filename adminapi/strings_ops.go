package adminapi

import "encoding/json"

// StringsOut is the table of a site's public texts: every key of its theme, of the modules on for it and of the core,
// and the keys it overrides, with what each language shows without an override.
type StringsOut struct {
	Theme   string         `json:"theme" doc:"The name of the site's theme"`
	Locales []string       `json:"locales" nullable:"false" doc:"The site's languages, default first"`
	Keys    []StringKeyOut `json:"keys" nullable:"false" doc:"Theme keys, then each module's, then the core's, then unused ones; by key within each"`
}

// StringKeyOut is one key of the table.
type StringKeyOut struct {
	Key    string                   `json:"key"`
	Source string                   `json:"source" enum:"theme,module,core,unused" doc:"Who ships the key; unused: only an override has it"`
	Module string                   `json:"module,omitempty" doc:"The module, when source is module"`
	Plural bool                     `json:"plural" doc:"The text has one form per CLDR plural category"`
	Langs  map[string]StringLangOut `json:"langs" doc:"By language code, every language of the site"`
}

// StringLangOut is one key in one language.
type StringLangOut struct {
	Default   json.RawMessage `json:"default,omitempty" doc:"What the site shows without an override: a string or an object of plural forms; absent: the key itself"`
	From      string          `json:"from,omitempty" doc:"The language Default comes from when this one has no text"`
	Missing   bool            `json:"missing" doc:"Neither the theme nor a module has a text in this language"`
	Override  json.RawMessage `json:"override,omitempty" doc:"The site's own text: a string or an object of plural forms"`
	UpdatedAt string          `json:"updatedAt,omitempty" doc:"When the override was saved, UTC, 2006-01-02T15:04:05Z"`
}

// StringIn sets or (empty text) removes the override of one key in one language.
type StringIn struct {
	Locale string          `json:"locale"`
	Key    string          `json:"key"`
	Text   json.RawMessage `json:"text" doc:"A string, or an object of texts by CLDR plural category with other; \"\" or {} removes the override"`
}
