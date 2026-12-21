package app

import (
	"cmp"
	"fmt"
	"html"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"openholm.com/core/theme"
)

// /_dev/templates: per template, since the dev server started, the calls and the
// total and longest time, and a hint for a template that rendered the same output many times in one request.

const (
	devTemplatesPath = "/_dev/templates"
	// devRepeatHint is how many identical outputs of one template in one request earn the "wrap in cached" hint.
	devRepeatHint = 10
)

type devMetrics struct {
	mu    sync.Mutex
	stats map[string]*tplStat
}

// tplStat is one template's numbers. Times include the templates it executed.
type tplStat struct {
	calls      int
	total, max time.Duration
	repeats    int // the most identical outputs in one request
}

func newDevMetrics() *devMetrics { return &devMetrics{stats: map[string]*tplStat{}} }

// add counts one request's executions.
func (m *devMetrics) add(execs []theme.Exec) {
	type out struct {
		name string
		sum  uint64
	}
	same := map[out]int{}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range execs {
		s := m.stat(e.Name)
		s.calls++
		s.total += e.Dur
		s.max = max(s.max, e.Dur)
		same[out{e.Name, e.Sum}]++
	}
	for k, n := range same {
		s := m.stat(k.name)
		s.repeats = max(s.repeats, n)
	}
}

func (m *devMetrics) stat(name string) *tplStat {
	s := m.stats[name]
	if s == nil {
		s = &tplStat{}
		m.stats[name] = s
	}
	return s
}

// snapshot copies the numbers.
func (m *devMetrics) snapshot() map[string]tplStat {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]tplStat, len(m.stats))
	for k, v := range m.stats {
		out[k] = *v
	}
	return out
}

// serve answers /_dev/templates: a table sorted by ?sort= (total, the default; calls, max or name).
func (m *devMetrics) serve(w http.ResponseWriter, r *http.Request) {
	stats := m.snapshot()
	by := r.URL.Query().Get("sort")
	names := slices.Collect(maps.Keys(stats))
	slices.SortFunc(names, func(a, b string) int {
		x, y := stats[a], stats[b]
		var c int
		switch by {
		case "name":
			return strings.Compare(a, b)
		case "calls":
			c = cmp.Compare(y.calls, x.calls)
		case "max":
			c = cmp.Compare(y.max, x.max)
		default:
			c = cmp.Compare(y.total, x.total)
		}
		return cmp.Or(c, strings.Compare(a, b))
	})
	var sb strings.Builder
	sb.WriteString(devMetricsHead)
	sb.WriteString(`<table><tr><th><a href="?sort=name">Template</a></th><th><a href="?sort=calls">Calls</a></th>` +
		`<th><a href="?sort=total">Total ms</a></th><th><a href="?sort=max">Max ms</a></th></tr>`)
	for _, n := range names {
		s := stats[n]
		fmt.Fprintf(&sb, "<tr><td>%s</td><td>%d</td><td>%s</td><td>%s</td></tr>\n",
			html.EscapeString(n), s.calls, ms(s.total), ms(s.max))
		if s.repeats >= devRepeatHint {
			fmt.Fprintf(&sb, `<tr class="hint"><td colspan="4">%s rendered the same output %d times in one request: wrap in cached</td></tr>`+"\n",
				html.EscapeString(n), s.repeats)
		}
	}
	sb.WriteString("</table></body></html>\n")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte(sb.String()))
}

func ms(d time.Duration) string { return fmt.Sprintf("%.2f", float64(d)/float64(time.Millisecond)) }

const devMetricsHead = `<!doctype html>
<html><head><meta charset="utf-8"><title>openholm dev: templates</title>
<style>body{margin:24px;font:14px/1.5 system-ui,sans-serif}table{border-collapse:collapse}
th,td{padding:4px 12px;border-bottom:1px solid #ddd;text-align:right}th:first-child,td:first-child{text-align:left}
th a{color:inherit}tr.hint td{text-align:left;color:#8a5a00;background:#fff6e0}</style>
</head><body><h1>Templates</h1>
<p>Since the server started. Times include the templates a template executed; {{template}} calls count in their caller.</p>
`
