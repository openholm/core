package themetest_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"testing/fstest"

	"openholm.com/core/app"
	"openholm.com/core/config"
	"openholm.com/core/module"
	"openholm.com/core/themekit"
	"openholm.com/core/themetest"
)

// memTheme hides the source dir themekit takes from the caller (this package dir).
type memTheme struct{ module.Theme }

func (memTheme) SourceDir() string { return "" }

// stubColl is a collection theme check never calls.
type stubColl struct{ module.Collection }

// blocksMod is a blocks stand-in with module block hero {title, caption}.
type blocksMod struct{}

// Info names it "fakeblocks", not "blocks": the core default theme would need the real blocks funcs.
func (blocksMod) Info() module.Info { return module.Info{Name: "fakeblocks", Version: "0.1.0"} }
func (blocksMod) Register(r module.Registrar) error {
	r.Collection(module.CollectionDef{Type: "pages.page", Label: "Pages", Section: "content", TitleField: "title", Impl: stubColl{},
		Fields: json.RawMessage(`{"type":"object","required":["title"],"properties":{"title":{"type":"string"}}}`),
		Blocks: func(string) map[string]module.BlockSchema {
			return map[string]module.BlockSchema{"hero": {Label: "Hero", Schema: json.RawMessage(
				`{"type":"object","properties":{"title":{"type":"string"},"caption":{"type":"string"}}}`)}}
		}})
	return nil
}

// recorder is a testing.TB that records Errorf and Logf.
type recorder struct {
	testing.TB
	errs, logs []string
}

func (r *recorder) Helper() {}
func (r *recorder) Errorf(format string, a ...any) {
	r.errs = append(r.errs, fmt.Sprintf(format, a...))
}
func (r *recorder) Logf(format string, a ...any) { r.logs = append(r.logs, fmt.Sprintf(format, a...)) }

func TestCheck(t *testing.T) {
	th := memTheme{themekit.New(fstest.MapFS{
		"theme.json":       {Data: []byte(`{"id":"tt","name":"tt","version":"0.1.0"}`)},
		"theme.go":         {Data: []byte("package x\n")},
		"blocks/hero.html": {Data: []byte(`{{define "block/hero"}}{{ .Data.title }}{{ .Data.titel }}{{end}}`)},
	}, nil)}
	a, err := app.New(context.Background(), config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir()}, blocksMod{}, th)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	r := &recorder{TB: t}
	themetest.Check(r, a, "tt")
	if len(r.errs) != 1 || r.errs[0] != `blocks/hero.html:1: block hero: field "titel" is not in the schema (did you mean "title"?)` {
		t.Errorf("errors = %q", r.errs)
	}
	if len(r.logs) != 1 || r.logs[0] != `theme.json:1: warning: block hero: field "caption" is offered in the editor but nothing renders it` {
		t.Errorf("logs = %q", r.logs)
	}
}
