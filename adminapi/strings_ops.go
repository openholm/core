package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/module"
)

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

// ErrStringsLocale: the table was asked for a language the site does not have.
var ErrStringsLocale = errors.New("not a language of this site")

type stringsOut struct{ Body StringsOut }

type listStringsIn struct {
	Site   int64  `path:"site"`
	Locale string `query:"locale" doc:"Only this language; left out: every language of the site"`
}

type putStringsIn struct {
	Site int64 `path:"site"`
	Body struct {
		Strings []StringIn `json:"strings" minItems:"1" maxItems:"500" doc:"The overrides to set or remove; the others stay"`
	}
}

// registerStringsOps serves the site's overrides of public texts: themes.manage, and a token with the settings grant.
func registerStringsOps(api huma.API, d Deps) {
	access := Access{SitePerm: PermThemes, Token: TokenSettings}
	tags := []string{"theme"}
	const path = "/sites/{site}/strings"
	unavailable := func() error { return problem(http.StatusNotFound, "not_found", "texts are not available") }

	Register(api, access, huma.Operation{
		OperationID: "strings-list", Method: http.MethodGet, Path: path, Tags: tags,
		Summary: "The public texts of the site's theme, modules and core with what each language shows, and the site's overrides",
	}, func(ctx context.Context, in *listStringsIn) (*stringsOut, error) {
		if d.StringsTable == nil {
			return nil, unavailable()
		}
		st, _ := SiteFrom(ctx)
		out, err := d.StringsTable(ctx, st.ID, in.Locale)
		if errors.Is(err, ErrStringsLocale) {
			return nil, problem(http.StatusUnprocessableEntity, "invalid_locale", err.Error(), fieldErr("/locale", err.Error()))
		}
		if err != nil {
			return nil, fail(ctx, "strings", err)
		}
		return &stringsOut{Body: out}, nil
	})

	Register(api, access, huma.Operation{
		OperationID: "strings-put", Method: http.MethodPut, Path: path, Tags: tags,
		Summary: "Set or remove overrides of public texts; live at once, no drafts. Answers the new table",
	}, func(ctx context.Context, in *putStringsIn) (*stringsOut, error) {
		if d.StringsTable == nil || d.PutStrings == nil {
			return nil, unavailable()
		}
		st, _ := SiteFrom(ctx)
		u, _ := UserFrom(ctx)
		if err := d.PutStrings(ctx, st.ID, in.Body.Strings, u.ID); err != nil {
			var vv module.ValidationError
			if errors.As(err, &vv) {
				errs := make([]error, len(vv.Errors))
				for i, f := range vv.Errors {
					errs[i] = fieldErr(f.Pointer, f.Message)
				}
				return nil, problem(http.StatusUnprocessableEntity, "invalid_strings", "the texts are not valid", errs...)
			}
			return nil, fail(ctx, "strings", err)
		}
		out, err := d.StringsTable(ctx, st.ID, "")
		if err != nil {
			return nil, fail(ctx, "strings", err)
		}
		return &stringsOut{Body: out}, nil
	})
}
