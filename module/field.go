package module

import (
	"fmt"
	"html/template"
	"strconv"
	"strings"
)

// Field marks: in a draft preview every object of a block's data knows its place in the data, so the template func
// field can name the field an element shows and a click on it can focus that field in the editor.

// fieldKey holds the JSON pointer of an object in the data around it. It is no template identifier: .x never reads it.
const fieldKey = "openholm:path"

var pointerEscaper = strings.NewReplacer("~", "~0", "/", "~1")

// MarkFields writes into every non-empty object of data its JSON pointer; data itself is the root. Lists of spans are
// left alone. Only for a preview: a page for readers is rendered from unmarked data.
func MarkFields(data map[string]any) { markAt(data, "") }

func markAt(v any, pointer string) {
	switch t := v.(type) {
	case map[string]any:
		if len(t) == 0 {
			return // it stays empty: {{ with .link }} must answer as on the public page
		}
		for k, c := range t {
			if k != fieldKey && k != "spans" {
				markAt(c, pointer+"/"+pointerEscaper.Replace(k))
			}
		}
		t[fieldKey] = pointer
	case []any:
		for i, c := range t {
			markAt(c, pointer+"/"+strconv.Itoa(i))
		}
	}
}

// MarkRoot marks data alone as the root, unless it is empty or marked already: for data a prepare step made anew.
func MarkRoot(data map[string]any) {
	if _, ok := data[fieldKey]; !ok && len(data) > 0 {
		data[fieldKey] = ""
	}
}

// FieldAttr is the template func field: the attribute that names the field called name of v, with a space before it.
// v is an object of a block's data or, for a field of the entry itself, the page's View. Outside a preview, and for
// anything else, it is empty. More steps (indexes and names) reach inside a field whose items carry no mark: a list of
// pictures or of texts.
func FieldAttr(v any, name string, steps ...any) template.HTMLAttr {
	var pointer string
	switch t := v.(type) {
	case map[string]any:
		p, ok := t[fieldKey].(string)
		if !ok {
			return ""
		}
		pointer = p
	case View:
		if !t.Preview {
			return ""
		}
	default:
		return ""
	}
	pointer += "/" + pointerEscaper.Replace(name)
	for _, step := range steps {
		pointer += "/" + pointerEscaper.Replace(fmt.Sprint(step))
	}
	return template.HTMLAttr(` data-openholm-field="` + template.HTMLEscapeString(pointer) + `"`)
}
