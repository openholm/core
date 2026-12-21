package media

import (
	"bytes"
	"encoding/json"
)

// FieldOpts shapes a media field of a schema.
type FieldOpts struct {
	Types []string // allowed kinds: image, svg, gif, pdf, video; none means image
	Pair  bool     // offer a "Dark version" slot
	Title string   // the field's title
	Label string   // its help line (JSON Schema description)
}

// Field returns the JSON Schema of a media field: the stored value {"id", "alt", "dark"?: {"id"}}, marked
// "x-openholm-widget": "media" for the admin and the reference index. "lcp" is set in views only, never stored.
func Field(o FieldOpts) string {
	types := o.Types
	if len(types) == 0 {
		types = []string{KindImage}
	}
	type idOnly struct {
		Type       string            `json:"type"`
		Additional bool              `json:"additionalProperties"`
		Required   []string          `json:"required"`
		Properties map[string]idProp `json:"properties"`
	}
	type field struct {
		Type        string `json:"type"`
		Title       string `json:"title,omitempty"`
		Description string `json:"description,omitempty"`
		Widget      string `json:"x-openholm-widget"`
		Media       struct {
			Types []string `json:"types"`
			Pair  bool     `json:"pair"`
		} `json:"x-openholm-media"`
		Additional bool     `json:"additionalProperties"`
		Required   []string `json:"required"`
		Properties struct {
			ID   idProp  `json:"id"`
			Alt  altProp `json:"alt"`
			Dark *idOnly `json:"dark,omitempty"`
		} `json:"properties"`
	}
	f := field{Type: "object", Title: o.Title, Description: o.Label, Widget: "media", Required: []string{"id"}}
	f.Media.Types, f.Media.Pair = types, o.Pair
	f.Properties.ID = pidProp
	f.Properties.Alt = altProp{Type: "string", MaxLength: 300}
	if o.Pair {
		f.Properties.Dark = &idOnly{Type: "object", Required: []string{"id"}, Properties: map[string]idProp{"id": pidProp}}
	}
	b, err := marshalPlain(f)
	if err != nil {
		panic("media: field schema: " + err.Error())
	}
	return string(b)
}

type idProp struct {
	Type    string `json:"type"`
	Pattern string `json:"pattern"`
}

type altProp struct {
	Type      string `json:"type"`
	MaxLength int    `json:"maxLength"`
}

var pidProp = idProp{Type: "string", Pattern: "^[0-9a-f]{12}$"}

// marshalPlain is json.Marshal without HTML escaping: a schema is not HTML.
func marshalPlain(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}
