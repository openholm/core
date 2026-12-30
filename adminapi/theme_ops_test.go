package adminapi

import (
	"encoding/json"
	"testing"

	"openholm.com/core/module"
)

// Advice about a valid value is not a schema error the old theme hid.
func TestHiddenErrorsSkipAdvice(t *testing.T) {
	view := ManifestCollection{Fields: json.RawMessage(`{"type":"object","properties":{"summary":{"type":"string"}}}`)}
	cur := ManifestCollection{Fields: json.RawMessage(
		`{"type":"object","properties":{"summary":{"x-openholm-unused":true}}}`)}
	advice := module.FieldError{Pointer: "/fields/summary", Message: "x", Advice: true}
	hidden := module.FieldError{Pointer: "/fields/summary", Message: "x"}
	for _, c := range []struct {
		name  string
		warns []module.FieldError
		want  bool
	}{
		{"none", nil, false},
		{"advice", []module.FieldError{advice}, false},
		{"error", []module.FieldError{hidden}, true},
		{"both", []module.FieldError{advice, hidden}, true},
	} {
		if got := len((collCall{}).hiddenErrors(view, cur, module.Entry{Warnings: c.warns})) > 0; got != c.want {
			t.Errorf("%s: named = %v, want %v", c.name, got, c.want)
		}
	}
}
