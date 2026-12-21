package theme

import (
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"reflect"
	"runtime"
	"strings"
)

// Handle is what a theme-bound template func sees of the theme it renders in.
// A Handle is safe for concurrent use.
type Handle interface {
	// Has reports whether the theme (with defaults) defines the template.
	Has(name string) bool
	// First returns the first of names that is defined.
	First(names ...string) (string, bool)
	// Execute renders a template of the theme to trusted HTML. Nesting is capped like include's.
	Execute(name string, data any) (template.HTML, error)
	// Warn logs msg once per theme and key.
	Warn(key, msg string)
}

var errTooDeep = errors.New("nesting too deep")

// handle is the Handle of one Theme.
type handle struct{ t *Theme }

// ThemeOf is the theme a Handle given to a theme-bound func belongs to; nil for any other Handle (a test stub).
func ThemeOf(h Handle) *Theme {
	if hh, ok := h.(*handle); ok {
		return hh.t
	}
	return nil
}

func (h *handle) Has(name string) bool                 { return h.t.Has(name) }
func (h *handle) First(names ...string) (string, bool) { return h.t.First(names...) }

func (h *handle) Warn(key, msg string) { h.t.warnOnce(key, msg) }

// warnOnce logs msg the first time key is seen in this theme.
func (t *Theme) warnOnce(key, msg string) {
	if _, seen := t.warned.LoadOrStore(key, struct{}{}); !seen {
		slog.Warn(msg, "theme", t.Manifest.ID, "key", key)
	}
}

// Execute runs another template of the same theme. Each call starts a fresh Execute, so text/template's own
// depth limit never applies: nesting is capped here instead, or a self-executing template would overflow the stack.
func (h *handle) Execute(name string, data any) (template.HTML, error) {
	if executeDepth() > maxIncludeDepth {
		return "", errTooDeep
	}
	tpl := h.t.root.Lookup(name)
	if tpl == nil {
		return "", fmt.Errorf("template %q not found", name)
	}
	var sb strings.Builder
	exec := func(w io.Writer) error { return tpl.Execute(w, data) }
	var err error
	if tr := currentTrace(); tr != nil {
		err = tr.record(name, &sb, exec)
	} else {
		err = exec(&sb)
	}
	if err != nil {
		return "", err
	}
	return template.HTML(sb.String()), nil
}

// include executes another template of the same theme; a deprecated name runs its replacement.
// A missing block/* gives "" (warned once).
func (h *handle) include(name string, data any) (template.HTML, error) {
	target, ok := h.t.resolve(name)
	if !ok {
		if !strings.HasPrefix(name, "block/") {
			return "", fmt.Errorf("include: template %q not found", name)
		}
		h.Warn(name, "theme has no template for block")
		return "", nil
	}
	out, err := h.Execute(target, data)
	if err != nil {
		return "", fmt.Errorf("include %q: %w", name, err)
	}
	return out, nil
}

// executeFunc is the runtime name of (*handle).Execute; set in init to avoid an initialization cycle.
var executeFunc string

func init() {
	executeFunc = runtime.FuncForPC(reflect.ValueOf((*handle).Execute).Pointer()).Name()
}

// executeDepth counts Execute frames on the calling goroutine's stack (the caller's included).
// The stack is per goroutine, so concurrent requests do not affect each other.
func executeDepth() int {
	pcs := make([]uintptr, 256)
	for {
		n := runtime.Callers(2, pcs)
		if n < len(pcs) {
			pcs = pcs[:n]
			break
		}
		pcs = make([]uintptr, 2*len(pcs))
	}
	depth := 0
	frames := runtime.CallersFrames(pcs)
	for {
		f, more := frames.Next()
		if f.Function == executeFunc {
			depth++
		}
		if !more {
			return depth
		}
	}
}
