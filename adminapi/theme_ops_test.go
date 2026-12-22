package adminapi

import (
	"encoding/json"
	"testing"

	"openholm.com/core/module"
)

// Advice about a valid value is not a schema error the old theme hid.
func TestHidesErrorSkipsAdvice(t *testing.T) {
	view := ManifestCollection{Fields: json.RawMessage(`{"type":"object","properties":{"summary":{"type":"string"}}}`)}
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
		if got := hidesError(view, module.Entry{Warnings: c.warns}); got != c.want {
			t.Errorf("%s: hidesError = %v, want %v", c.name, got, c.want)
		}
	}
}
