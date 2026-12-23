package theme

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLoadPatterns(t *testing.T) {
	th, err := tryLoad(t, map[string]string{
		"patterns/faq.json":     `{"label":"FAQ","description":"Heading + 6 questions","blocks":[{"type":"heading","data":{}}]}`,
		"patterns/contact.json": `{"label":"Contact strip","blocks":[{"type":"paragraph","data":{}},{"type":"cta"}]}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := th.Patterns()
	if len(got) != 2 || got[0].ID != "contact" || got[1].ID != "faq" {
		t.Fatalf("patterns = %+v", got)
	}
	if got[1].Label != "FAQ" || got[1].Description != "Heading + 6 questions" {
		t.Errorf("faq = %+v", got[1])
	}
	if got[0].Description != "" {
		t.Errorf("contact description = %q", got[0].Description)
	}
	var bs []struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(got[0].Blocks, &bs); err != nil || len(bs) != 2 || bs[1].Type != "cta" {
		t.Errorf("blocks = %s (%v)", got[0].Blocks, err)
	}
}

func TestPatternsNone(t *testing.T) {
	th, err := tryLoad(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := th.Patterns(); len(got) != 0 {
		t.Fatalf("patterns = %+v", got)
	}
}

func TestLoadPatternsRefused(t *testing.T) {
	for name, tc := range map[string]struct{ file, body, want string }{
		"bad json":  {"patterns/a.json", `{`, `pattern "a"`},
		"no label":  {"patterns/a.json", `{"blocks":[]}`, `pattern "a": no label`},
		"not array": {"patterns/a.json", `{"label":"A","blocks":{}}`, `pattern "a": blocks must be an array`},
		"no type":   {"patterns/a.json", `{"label":"A","blocks":[{"data":{}}]}`, `pattern "a": block 0 has no type`},
		"bad id":    {"patterns/Bad Id.json", `{"label":"A","blocks":[]}`, `pattern "Bad Id": invalid id`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := tryLoad(t, map[string]string{tc.file: tc.body})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}
