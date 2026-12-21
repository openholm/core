package theme

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestSupportsParse(t *testing.T) {
	var m Manifest
	raw := `{"id":"t","supports":{"blocks":{"paragraph":"*","timeline":["entries"]},"types":{"pages.page":["title"]}}}`
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatal(err)
	}
	s := m.Supports
	if s == nil {
		t.Fatal("Supports is nil")
	}
	if !s.Blocks["paragraph"].All || len(s.Blocks["paragraph"].Names) != 0 {
		t.Errorf("paragraph = %+v, want All", s.Blocks["paragraph"])
	}
	if tl := s.Blocks["timeline"]; tl.All || !slices.Equal(tl.Names, []string{"entries"}) {
		t.Errorf("timeline = %+v, want [entries]", tl)
	}
	if p := s.Types["pages.page"]; p.All || !slices.Equal(p.Names, []string{"title"}) {
		t.Errorf("pages.page = %+v, want [title]", p)
	}
}

func TestSupportsParseEmptyList(t *testing.T) {
	var s Supports
	if err := json.Unmarshal([]byte(`{"blocks":{"divider":[]}}`), &s); err != nil {
		t.Fatal(err)
	}
	d := s.Blocks["divider"]
	if d.All || d.Names == nil || len(d.Names) != 0 {
		t.Errorf("divider = %+v, want an empty non-nil list", d)
	}
}

func TestSupportsParseBadValue(t *testing.T) {
	for _, raw := range []string{`{"blocks":{"x":3}}`, `{"blocks":{"x":"all"}}`, `{"types":{"x":[1]}}`} {
		var s Supports
		err := json.Unmarshal([]byte(raw), &s)
		if err == nil || !strings.Contains(err.Error(), `want "*" or a list`) {
			t.Errorf("%s: err = %v, want a list error", raw, err)
		}
	}
}

func TestSupportsAbsent(t *testing.T) {
	var m Manifest
	if err := json.Unmarshal([]byte(`{"id":"t"}`), &m); err != nil {
		t.Fatal(err)
	}
	if m.Supports != nil {
		t.Errorf("Supports = %+v, want nil", m.Supports)
	}
}
