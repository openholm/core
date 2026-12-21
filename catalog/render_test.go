package catalog

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func sampleDoc(internal bool) *Doc {
	return &Doc{
		Fits:       []string{"contact-form"},
		Industries: []string{"any"},
		Setup:      "S",
		Internal:   internal,
		Sections: []Section{
			{Heading: "For the client", Body: "A contact form."},
			{Heading: "Extension points", Body: "- none"},
		},
	}
}

func sampleCatalog() Catalog {
	return Catalog{
		Generated: "2026-12-05 10:00",
		Core:      Part{Name: "core", Version: "0.6.15"},
		Modules: []Part{
			{Name: "seo", Version: "0.1.5", Doc: sampleDoc(false)},
			{Name: "forms", Version: "0.3.0", Doc: sampleDoc(false)},
		},
		Themes: []Part{{Name: "product", Version: "0.2.0", Doc: sampleDoc(false)}},
	}
}

func TestMarkdownOrder(t *testing.T) {
	md := string(sampleCatalog().Markdown())
	last := -1
	for _, h := range []string{"## Size scale", "## Core", "## Modules", "### forms 0.3.0", "### seo 0.1.5", "## Themes", "### product 0.2.0", "## Fits index"} {
		i := strings.Index(md, "\n"+h+"\n")
		if i < 0 {
			t.Fatalf("heading %q missing:\n%s", h, md)
		}
		if i <= last {
			t.Fatalf("heading %q out of order:\n%s", h, md)
		}
		last = i
	}
	if !strings.HasPrefix(md, "# openholm catalog\n\nGenerated: 2026-12-05 10:00\n") {
		t.Errorf("bad header:\n%s", md)
	}
	for _, want := range []string{"| forms | 0.3.0 |", "| core | 0.6.15 |", "| product | 0.2.0 |", "`S` = configuration in the admin or a few lines of template, up to about half a day"} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestMarkdownNoDescription(t *testing.T) {
	c := sampleCatalog()
	c.Modules = []Part{{Name: "legacy", Version: "1.0.0", Facts: Facts{Routes: []string{"/legacy"}}}}
	md := string(c.Markdown())
	if !strings.Contains(md, "_no description_") || !strings.Contains(md, "/legacy") {
		t.Errorf("want no-description marker and routes:\n%s", md)
	}
	if strings.Contains(md, "- Permissions") {
		t.Errorf("empty fact lists must not render:\n%s", md)
	}
}

func TestMarkdownInternal(t *testing.T) {
	c := sampleCatalog()
	c.Modules = []Part{{Name: "media", Version: "0.1.0", Doc: sampleDoc(true)}}
	md := string(c.Markdown())
	if !strings.Contains(md, "### media 0.1.0 (internal)\n") {
		t.Errorf("internal marker missing:\n%s", md)
	}
	if !strings.Contains(md, "\n#### For the client\n") {
		t.Errorf("doc sections must become ####:\n%s", md)
	}
	// The mark is also in the version table and in the fits index.
	for _, want := range []string{"| media (internal) | 0.1.0 |\n", "| product | 0.2.0 |\n", "- `contact-form`: media (internal), product\n"} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q:\n%s", want, md)
		}
	}
}

func TestMarkdownLabelEqualToName(t *testing.T) {
	c := sampleCatalog()
	c.Modules[0].Facts = Facts{
		ContentTypes: []Schema{{Name: "blog.post", Label: "blog.post"}},
		Collections:  []Schema{{Name: "c", Label: "C"}},
	}
	md := string(c.Markdown())
	for _, want := range []string{"- Content types: blog.post\n", "- Collections: c (C)\n"} {
		if !strings.Contains(md, want) {
			t.Errorf("missing %q:\n%s", want, md)
		}
	}
}

func TestFitsIndex(t *testing.T) {
	c := sampleCatalog()
	c.Modules = append(c.Modules, Part{Name: "nodoc", Version: "1"})
	fits := c.Fits()
	if got, want := fits["contact-form"], []string{"forms", "product", "seo"}; !reflect.DeepEqual(got, want) {
		t.Errorf("fits = %v, want %v", got, want)
	}
	md := string(c.Markdown())
	if !strings.Contains(md, "- `contact-form`: forms, product, seo\n") {
		t.Errorf("index line missing:\n%s", md)
	}
}

func TestProblems(t *testing.T) {
	c := sampleCatalog()
	c.Modules[0].Problems = []string{"no ai.md"}
	c.Core.Problems = []string{"line 3: bad"}
	want := []string{"core: line 3: bad", "seo: no ai.md"}
	if got := c.Problems(); !reflect.DeepEqual(got, want) {
		t.Errorf("problems = %v, want %v", got, want)
	}
}

func TestNewPart(t *testing.T) {
	p := NewPart("x", "1", "d", nil, KindModule)
	if p.Doc != nil || !reflect.DeepEqual(p.Problems, []string{"no ai.md"}) {
		t.Errorf("nil src: %+v", p)
	}
	p = NewPart("x", "1", "d", []byte(moduleDoc), KindModule)
	if p.Doc == nil || len(p.Problems) != 0 || p.Description != "d" {
		t.Errorf("valid src: %+v", p)
	}
	p = NewPart("x", "1", "d", []byte("junk"), KindModule)
	if p.Doc != nil || len(p.Problems) == 0 {
		t.Errorf("bad src must have no Doc: %+v", p)
	}
}

func TestJSONRoundTrip(t *testing.T) {
	c := sampleCatalog()
	c.Modules[0].Doc.Extensions = []ExtensionPoint{{Mechanism: "`x` event", Size: "M", Text: "do it."}}
	c.Modules[0].Facts = Facts{
		Requires:    map[string]string{"forms": ">=0.1"},
		Routes:      []string{"/a"},
		Collections: []Schema{{Name: "c", Label: "C", Schema: json.RawMessage(`{"fields":[]}`)}},
		Starters:    []Starter{{ID: "s", Type: "page", Blocks: []string{"hero"}}},
	}
	out, err := c.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte(`"generated"`)) || !bytes.Contains(out, []byte(`"routes"`)) {
		t.Errorf("tags not camelCase:\n%s", out)
	}
	var back Catalog
	if err := json.Unmarshal(out, &back); err != nil {
		t.Fatal(err)
	}
	// MarshalIndent re-indents raw schemas; compare them compacted.
	for i := range back.Modules {
		for j, col := range back.Modules[i].Facts.Collections {
			var buf bytes.Buffer
			if err := json.Compact(&buf, col.Schema); err != nil {
				t.Fatal(err)
			}
			back.Modules[i].Facts.Collections[j].Schema = buf.Bytes()
		}
	}
	if !reflect.DeepEqual(c, back) {
		t.Errorf("round trip differs:\n%+v\n%+v", c, back)
	}
}
