package site

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

// readers returns the site as ByHost, ByID and List give it.
func readers(t *testing.T, s *Store, id int64) map[string]Site {
	t.Helper()
	ctx := context.Background()
	byHost, err := s.ByHost(ctx, "site.localhost")
	if err != nil {
		t.Fatal(err)
	}
	byID, err := s.ByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]Site{"ByHost": byHost, "ByID": byID, "List": list[0]}
}

func checkTest(t *testing.T, s *Store, id int64, want *ThemeTest) {
	t.Helper()
	for name, got := range readers(t, s, id) {
		if !reflect.DeepEqual(got.Test, want) {
			t.Errorf("%s: test = %+v, want %+v", name, got.Test, want)
		}
	}
}

func TestSaveTest(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	id := seed(t, s).ID
	checkTest(t, s, id, nil)

	if err := s.SaveTest(ctx, id, "one", []Arm{{Theme: "b", Share: 50}}, 0); err != nil {
		t.Fatal(err)
	}
	checkTest(t, s, id, &ThemeTest{Name: "one", Base: "default", Arms: []Arm{{Theme: "b", Share: 50}}})

	two := []Arm{{Theme: "c", Share: 20}, {Theme: "b", Share: 30}}
	if err := s.SaveTest(ctx, id, "two", two, 0); err != nil {
		t.Fatal(err)
	}
	checkTest(t, s, id, &ThemeTest{Name: "two", Base: "default", Arms: two})

	if err := s.StartTest(ctx, id, time.Now(), 0); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveTest(ctx, id, "three", []Arm{{Theme: "b", Share: 1}}, 0); !errors.Is(err, ErrTestRunning) {
		t.Errorf("save while running: %v, want ErrTestRunning", err)
	}
	if got := readers(t, s, id)["ByID"].Test; got == nil || got.Name != "two" {
		t.Errorf("running test changed: %+v", got)
	}
	if err := s.SaveTest(ctx, id+1, "x", []Arm{{Theme: "b", Share: 1}}, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("save for an unknown site: %v, want ErrNotFound", err)
	}
}

func TestStartTest(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	id := seed(t, s).ID
	now := time.Date(2026, 5, 4, 15, 2, 3, 456, time.FixedZone("x", 3*60*60))

	if err := s.StartTest(ctx, id, now, 0); !errors.Is(err, ErrNoTest) {
		t.Errorf("start without a draft: %v, want ErrNoTest", err)
	}
	arms := []Arm{{Theme: "b", Share: 50}}
	if err := s.SaveTest(ctx, id, "one", arms, 0); err != nil {
		t.Fatal(err)
	}
	readers(t, s, id) // fill the cache: the start must clear it
	if err := s.StartTest(ctx, id, now, 0); err != nil {
		t.Fatal(err)
	}
	checkTest(t, s, id, &ThemeTest{Name: "one", Base: "default", Arms: arms, Running: true,
		StartedAt: time.Date(2026, 5, 4, 12, 2, 3, 0, time.UTC)})
	if err := s.StartTest(ctx, id, now, 0); !errors.Is(err, ErrTestRunning) {
		t.Errorf("second start: %v, want ErrTestRunning", err)
	}

	if err := s.DeleteTest(ctx, id); err != nil {
		t.Fatal(err)
	}
	checkTest(t, s, id, nil)
	if err := s.DeleteTest(ctx, id); err != nil {
		t.Errorf("delete without a test: %v", err)
	}
}

func TestThemes(t *testing.T) {
	s := Site{Theme: "a"}
	if got := s.Themes(); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("without a test: %v", got)
	}
	s.Test = &ThemeTest{Base: "a", Arms: []Arm{{Theme: "b", Share: 10}, {Theme: "c", Share: 10}}}
	want := []string{"a", "b", "c"}
	if got := s.Themes(); !reflect.DeepEqual(got, want) {
		t.Errorf("with a test: %v, want %v", got, want)
	}
	s.Theme = "b"
	if got := s.Themes(); !reflect.DeepEqual(got, want) {
		t.Errorf("with another theme on the copy: %v, want %v", got, want)
	}
}

func TestVariant(t *testing.T) {
	ctx := context.Background()
	if v, ok := VariantFrom(ctx); ok {
		t.Errorf("empty context: %+v", v)
	}
	want := Variant{Test: "one", Theme: "b"}
	if got, ok := VariantFrom(WithVariant(ctx, want)); !ok || got != want {
		t.Errorf("VariantFrom = %+v, %v", got, ok)
	}
}

func TestTestIsCached(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	id := seed(t, s).ID
	if err := s.SaveTest(ctx, id, "one", []Arm{{Theme: "b", Share: 50}}, 0); err != nil {
		t.Fatal(err)
	}
	byHost := func() Site {
		t.Helper()
		got, err := s.ByHost(ctx, "site.localhost")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := byHost()
	if _, err := s.db.ExecContext(ctx, "UPDATE core_theme_tests SET name = 'raw' WHERE site_id = ?", id); err != nil {
		t.Fatal(err)
	}
	if got := byHost(); !reflect.DeepEqual(got.Test, first.Test) {
		t.Errorf("second read = %+v, want the cached %+v", got.Test, first.Test)
	}
	s.Invalidate()
	got := byHost()
	if got.Test.Name != "raw" {
		t.Errorf("after Invalidate: %+v", got.Test)
	}
	got.Test.Arms[0].Theme = "changed" // the answer that filled the cache
	got.Test.Name = "changed"
	cached := byHost()
	cached.Test.Arms[0].Theme = "changed" // an answer from the cache
	if again := byHost(); again.Test.Name != "raw" || again.Test.Arms[0].Theme != "b" {
		t.Errorf("a caller changed the cached test: %+v", again.Test)
	}
}

func TestSetThemeSettlesTheTest(t *testing.T) {
	ctx := context.Background()
	b, c := Arm{Theme: "b", Share: 30}, Arm{Theme: "c", Share: 20}
	for name, tc := range map[string]struct {
		arms    []Arm
		running bool
		theme   string
		want    *ThemeTest
	}{
		"running":              {[]Arm{b, c}, true, "d", nil},
		"draft loses the arm":  {[]Arm{b, c}, false, "b", &ThemeTest{Name: "one", Base: "b", Arms: []Arm{c}}},
		"draft with no arm":    {[]Arm{b}, false, "b", nil},
		"draft, another theme": {[]Arm{b}, false, "d", &ThemeTest{Name: "one", Base: "d", Arms: []Arm{b}}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			id := seed(t, s).ID
			if err := s.SaveTest(ctx, id, "one", tc.arms, 0); err != nil {
				t.Fatal(err)
			}
			if tc.running {
				if err := s.StartTest(ctx, id, time.Now(), 0); err != nil {
					t.Fatal(err)
				}
			}
			readers(t, s, id)
			if err := s.SetTheme(ctx, id, tc.theme); err != nil {
				t.Fatal(err)
			}
			checkTest(t, s, id, tc.want)
		})
	}
}
