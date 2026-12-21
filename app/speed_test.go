package app

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/uptrace/bun"

	"openholm.com/core/menus"
	"openholm.com/core/module"
)

// sqlLog is a bun hook recording the text of every query.
type sqlLog struct {
	mu sync.Mutex
	q  []string
}

func (*sqlLog) BeforeQuery(ctx context.Context, _ *bun.QueryEvent) context.Context { return ctx }
func (l *sqlLog) AfterQuery(_ context.Context, e *bun.QueryEvent) {
	l.mu.Lock()
	l.q = append(l.q, e.Query)
	l.mu.Unlock()
}

// count returns how many recorded queries contain substr.
func (l *sqlLog) count(substr string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, q := range l.q {
		if strings.Contains(q, substr) {
			n++
		}
	}
	return n
}

func TestMenuOncePerRequest(t *testing.T) {
	m := regMod{"m3", func(r module.Registrar) {
		r.PageResolver(func(_ context.Context, _ int64, _, doc, _ string) (string, string, bool) {
			return "/" + doc, doc, true
		})
		r.Templates(fstest.MapFS{"m3.html": {Data: []byte(
			`{{define "m3"}}<nav>{{range $.Menu "header"}}[{{.Label}}]{{end}}{{range $.Menu "header"}}[{{.Label}}]{{end}}` +
				`{{range $.Menu "header"}}[{{.Label}}]{{end}}</nav>{{end}}`)}})
		rd := r.Renderer()
		r.PublicRoute("GET", "/m3", func(w http.ResponseWriter, req *http.Request) {
			rd.Render(w, req, 200, "m3", docData{"d1"})
		})
	}}
	a, _, _ := newApp(t, m)
	s := createSite(t, a, "t.localhost", "t")
	items := []menus.Item{{ID: -1, Kind: menus.KindPage, Type: "pages.page", Doc: "d1"}}
	if err := a.menus.Save(context.Background(), s.ID, "header", items, 0); err != nil {
		t.Fatal(err)
	}
	log := &sqlLog{}
	a.db.AddQueryHook(log)

	if got, want := nav(t, a, "/m3"), "[d1][d1][d1]"; got != want {
		t.Fatalf("nav = %s, want %s", got, want)
	}
	if n := log.count("core_menu_items"); n != 1 {
		t.Errorf("menu queries in one request = %d, want 1", n)
	}
	// The memo lives for one request: the next one reads again (a query keeps it out of the render cache).
	nav(t, a, "/m3?again")
	if n := log.count("core_menu_items"); n != 2 {
		t.Errorf("menu queries in two requests = %d, want 2", n)
	}
}

// Every write command, a module's and a failed one included, appends a flush row to the change log; a read-only one
// does not.
func TestCLIWriteAppendsFlush(t *testing.T) {
	said := &helloMod{}
	a, _, _ := newApp(t, said)
	ctx := context.Background()

	s := createSite(t, a, "t.localhost", "t")
	if err := a.RunCommand(ctx, []string{"user", "list"}); err != nil {
		t.Fatal(err)
	}
	if n := flushRows(t, a); n != 0 {
		t.Fatalf("a read-only command appended %d flush rows", n)
	}
	for i, args := range [][]string{
		{"site", "host", "add", "--site", strconv.FormatInt(s.ID, 10), "--host", "www.t.localhost"},
		{"hello", "say", "hi"}, // a module command
	} {
		if err := a.RunCommand(ctx, args); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if n := flushRows(t, a); n != i+1 {
			t.Errorf("command %d %v: flush rows = %d, want %d", i, args, n, i+1)
		}
	}
	// A failed command may have written before it failed, so it appends too.
	if err := a.RunCommand(ctx, []string{"site", "host", "add", "--site", "nope", "--host", "x.localhost"}); err == nil {
		t.Fatal("expected an error")
	}
	if n := flushRows(t, a); n != 3 {
		t.Errorf("after a failed write command flush rows = %d, want 3", n)
	}
}

func TestSiteNameChangeInvalidatesHostCache(t *testing.T) {
	a, _, _ := newApp(t, &helloMod{})
	ctx := context.Background()
	s := createSite(t, a, "t.localhost", "t")
	if got, err := a.sites.ByHost(ctx, "t.localhost"); err != nil || got.Name != "Test Site" {
		t.Fatalf("ByHost = %+v, %v", got, err)
	}
	put(t, a, s.ID, "general", `{"name":"Renamed"}`)
	if got, _ := a.sites.ByHost(ctx, "t.localhost"); got.Name != "Renamed" {
		t.Errorf("after a name change ByHost name = %q, want Renamed", got.Name)
	}
}
