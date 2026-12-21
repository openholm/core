package views

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/auth"
	"openholm.com/core/db"
	"openholm.com/core/internal/coremig"
	"openholm.com/core/migrate"
	"openholm.com/core/site"
)

var t0 = time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

type env struct {
	st        *Store
	b         *bun.DB
	site      int64
	u1, u2    int64
	ctx       context.Context
	pagesType string
	postsType string
	drafts    json.RawMessage
	missingEn json.RawMessage
	now       *time.Time
}

// newEnv returns a Store over a migrated temp DB with one site and two users.
func newEnv(t *testing.T) env {
	t.Helper()
	ctx := context.Background()
	b, err := db.Open(ctx, db.Options{Path: filepath.Join(t.TempDir(), "openholm.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if err := migrate.Up(ctx, b, []migrate.Set{{Owner: "core", FS: coremig.FS}}); err != nil {
		t.Fatal(err)
	}
	s, err := site.NewStore(b).Create(ctx, site.CreateInput{Name: "one", Host: "one.localhost", DefaultLocale: "en", Theme: "t"})
	if err != nil {
		t.Fatal(err)
	}
	users := auth.NewStore(b)
	a, err := users.CreateUser(ctx, "a@example.com", "A", "secret-password-1", true)
	if err != nil {
		t.Fatal(err)
	}
	c, err := users.CreateUser(ctx, "b@example.com", "B", "secret-password-2", false)
	if err != nil {
		t.Fatal(err)
	}
	now := t0
	return env{
		st: NewStore(b, func() time.Time { return now }), b: b, site: s.ID, u1: a.ID, u2: c.ID, ctx: ctx,
		pagesType: "pages.page", postsType: "blog.post",
		drafts:    json.RawMessage(`{"v":1,"status":["draft"]}`),
		missingEn: json.RawMessage(`{"v":1,"coverage":{"locale":"en","shapes":["none"]}}`),
		now:       &now,
	}
}

func (e env) view(user int64, typ, name string, params json.RawMessage) View {
	return View{SiteID: e.site, UserID: user, Type: typ, Name: name, Params: params}
}

func TestCreateList(t *testing.T) {
	e := newEnv(t)
	if _, err := e.st.Create(e.ctx, e.view(e.u1, e.pagesType, "Missing en", e.missingEn)); err != nil {
		t.Fatal(err)
	}
	*e.now = t0.Add(time.Minute)
	made, err := e.st.Create(e.ctx, e.view(e.u1, e.pagesType, "Drafts", e.drafts))
	if err != nil {
		t.Fatal(err)
	}
	if made.ID == 0 || !made.CreatedAt.Equal(t0.Add(time.Minute)) || !made.UpdatedAt.Equal(made.CreatedAt) {
		t.Errorf("made %+v", made)
	}
	got, err := e.st.List(e.ctx, e.site, e.u1, e.pagesType)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "Drafts" || got[1].Name != "Missing en" {
		t.Fatalf("list %+v", got)
	}
	if string(got[0].Params) != string(e.drafts) || string(got[1].Params) != string(e.missingEn) {
		t.Errorf("params %s / %s", got[0].Params, got[1].Params)
	}
	if got[0].Type != e.pagesType || got[0].SiteID != e.site || got[0].UserID != e.u1 {
		t.Errorf("row %+v", got[0])
	}
}

func TestNameTrimAndLength(t *testing.T) {
	e := newEnv(t)
	v, err := e.st.Create(e.ctx, e.view(e.u1, e.pagesType, "  a ", e.drafts))
	if err != nil || v.Name != "a" {
		t.Fatalf("trim: %+v %v", v, err)
	}
	for _, name := range []string{"", "   ", strings.Repeat("я", MaxName+1)} {
		if _, err := e.st.Create(e.ctx, e.view(e.u1, e.pagesType, name, e.drafts)); !errors.Is(err, ErrInvalid) {
			t.Errorf("name %q: %v, want ErrInvalid", name, err)
		}
	}
	if _, err := e.st.Create(e.ctx, e.view(e.u1, e.pagesType, strings.Repeat("я", MaxName), e.drafts)); err != nil {
		t.Errorf("80 characters: %v", err)
	}
}

func TestParamsMustBeObject(t *testing.T) {
	e := newEnv(t)
	big := json.RawMessage(`{"q":"` + strings.Repeat("x", MaxParams) + `"}`)
	for _, p := range []json.RawMessage{json.RawMessage(`[1]`), json.RawMessage(`"x"`), json.RawMessage(`{`), nil, big} {
		if _, err := e.st.Create(e.ctx, e.view(e.u1, e.pagesType, "v", p)); !errors.Is(err, ErrInvalid) {
			t.Errorf("params %.20s: %v, want ErrInvalid", p, err)
		}
	}
	v, err := e.st.Create(e.ctx, e.view(e.u1, e.pagesType, "v", e.drafts))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Update(e.ctx, e.site, e.u1, v.ID, nil, json.RawMessage(`[]`)); !errors.Is(err, ErrInvalid) {
		t.Errorf("update with array: %v", err)
	}
}

func TestNameTaken(t *testing.T) {
	e := newEnv(t)
	if _, err := e.st.Create(e.ctx, e.view(e.u1, e.pagesType, "Drafts", e.drafts)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Create(e.ctx, e.view(e.u1, e.pagesType, "Drafts", e.missingEn)); !errors.Is(err, ErrNameTaken) {
		t.Errorf("same name: %v, want ErrNameTaken", err)
	}
	if _, err := e.st.Create(e.ctx, e.view(e.u2, e.pagesType, "Drafts", e.drafts)); err != nil {
		t.Errorf("other user: %v", err)
	}
	if _, err := e.st.Create(e.ctx, e.view(e.u1, e.postsType, "Drafts", e.drafts)); err != nil {
		t.Errorf("other type: %v", err)
	}
	other, err := e.st.Create(e.ctx, e.view(e.u1, e.pagesType, "Other", e.drafts))
	if err != nil {
		t.Fatal(err)
	}
	name := "Drafts"
	if _, err := e.st.Update(e.ctx, e.site, e.u1, other.ID, &name, nil); !errors.Is(err, ErrNameTaken) {
		t.Errorf("rename onto a taken name: %v", err)
	}
}

func TestUpdate(t *testing.T) {
	e := newEnv(t)
	v, err := e.st.Create(e.ctx, e.view(e.u1, e.pagesType, "Drafts", e.drafts))
	if err != nil {
		t.Fatal(err)
	}
	*e.now = t0.Add(time.Hour)
	name := " Old drafts "
	got, err := e.st.Update(e.ctx, e.site, e.u1, v.ID, &name, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Old drafts" || string(got.Params) != string(e.drafts) || !got.UpdatedAt.Equal(t0.Add(time.Hour)) || !got.CreatedAt.Equal(t0) {
		t.Errorf("rename: %+v", got)
	}
	got, err = e.st.Update(e.ctx, e.site, e.u1, v.ID, nil, e.missingEn)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Old drafts" || string(got.Params) != string(e.missingEn) {
		t.Errorf("params: %+v", got)
	}
}

func TestOtherUsersViewNotFound(t *testing.T) {
	e := newEnv(t)
	v, err := e.st.Create(e.ctx, e.view(e.u1, e.pagesType, "Drafts", e.drafts))
	if err != nil {
		t.Fatal(err)
	}
	name := "Mine"
	if _, err := e.st.Update(e.ctx, e.site, e.u2, v.ID, &name, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("update: %v, want ErrNotFound", err)
	}
	if err := e.st.Delete(e.ctx, e.site, e.u2, v.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete: %v, want ErrNotFound", err)
	}
	if got, _ := e.st.List(e.ctx, e.site, e.u2, e.pagesType); len(got) != 0 {
		t.Errorf("other user's list: %+v", got)
	}
	if err := e.st.Delete(e.ctx, e.site, e.u1, v.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.st.List(e.ctx, e.site, e.u1, e.pagesType); len(got) != 0 {
		t.Errorf("after delete: %+v", got)
	}
	if err := e.st.Delete(e.ctx, e.site, e.u1, v.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}

func TestCascade(t *testing.T) {
	e := newEnv(t)
	if _, err := e.st.Create(e.ctx, e.view(e.u1, e.pagesType, "Drafts", e.drafts)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Create(e.ctx, e.view(e.u2, e.pagesType, "Drafts", e.drafts)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.ExecContext(e.ctx, "DELETE FROM core_users WHERE id = ?", e.u1); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.b.NewSelect().Table("core_saved_views").ColumnExpr("count(*)").Scan(e.ctx, &n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("after the user is deleted: %d views, want 1", n)
	}
	if _, err := e.b.ExecContext(e.ctx, "DELETE FROM core_sites WHERE id = ?", e.site); err != nil {
		t.Fatal(err)
	}
	if err := e.b.NewSelect().Table("core_saved_views").ColumnExpr("count(*)").Scan(e.ctx, &n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("after the site is deleted: %d views, want 0", n)
	}
}
