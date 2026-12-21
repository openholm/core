package media

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// WithAlts sets the alt text of media values in doc, the JSON found at pointer base of a document (an entry's
// "/fields" or "/blocks"). alts maps a value's pointer from the document root (Ref.Path) to its alt; pointers
// outside base or to no object are skipped. changed is false, and doc is returned as is, when nothing changed.
// Numbers keep their digits; the output is compact with sorted keys.
func WithAlts(doc json.RawMessage, base string, alts map[string]string) (out json.RawMessage, changed bool, err error) {
	return withAlts(doc, base, alts, false)
}

// FillAlts is WithAlts for the values whose alt is empty or missing: a use that has an alt keeps it (a
// default alt fills only the uses that have none yet).
func FillAlts(doc json.RawMessage, base string, alts map[string]string) (out json.RawMessage, changed bool, err error) {
	return withAlts(doc, base, alts, true)
}

// AltAt is the alt of the media value at pointer path (from the document root) of doc, the JSON at base; "" when
// there is none.
func AltAt(doc json.RawMessage, base, path string) string {
	rest, ok := strings.CutPrefix(path, base+"/")
	if !ok || len(doc) == 0 {
		return ""
	}
	var root any
	if json.Unmarshal(doc, &root) != nil {
		return ""
	}
	obj, _ := at(root, strings.Split(rest, "/")).(map[string]any)
	alt, _ := obj["alt"].(string)
	return alt
}

func withAlts(doc json.RawMessage, base string, alts map[string]string, onlyEmpty bool) (out json.RawMessage, changed bool, err error) {
	if len(doc) == 0 || len(alts) == 0 {
		return doc, false, nil
	}
	var root any
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return doc, false, err
	}
	for path, alt := range alts {
		rest, ok := strings.CutPrefix(path, base+"/")
		if !ok {
			continue
		}
		obj, ok := at(root, strings.Split(rest, "/")).(map[string]any)
		if !ok {
			continue
		}
		if cur, ok := obj["alt"].(string); ok && (cur == alt || (onlyEmpty && cur != "")) {
			continue
		}
		obj["alt"] = alt
		changed = true
	}
	if !changed {
		return doc, false, nil
	}
	b, err := marshalPlain(root)
	if err != nil {
		return doc, false, err
	}
	return b, true, nil
}

// at follows pointer tokens from v; nil when they lead nowhere.
func at(v any, tokens []string) any {
	for _, tok := range tokens {
		tok = strings.ReplaceAll(strings.ReplaceAll(tok, "~1", "/"), "~0", "~")
		switch c := v.(type) {
		case map[string]any:
			v = c[tok]
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(c) {
				return nil
			}
			v = c[i]
		default:
			return nil
		}
	}
	return v
}
