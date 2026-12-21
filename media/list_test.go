package media

import (
	"bytes"
	"context"
	"slices"
	"testing"
)

// names lists the display names of items.
func names(items []Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Name
	}
	return out
}

func TestMediaListNameSortAndSearchCase(t *testing.T) {
	s, _, _ := newStore(t)
	ctx := context.Background()
	for i, name := range []string{"beta", "Alpha", "ёлка", "Ёж", "alpha"} {
		it := Item{SiteID: 1, Kind: KindImage, MIME: "image/png", Name: name, Size: 5, SHA256: "sha" + string(rune('a'+i))}
		if err := s.Create(ctx, &it, bytes.NewReader([]byte("bytes"))); err != nil {
			t.Fatal(err)
		}
	}
	got, _, err := s.List(ctx, ListQuery{SiteID: 1, Sort: SortName})
	if err != nil {
		t.Fatal(err)
	}
	order := names(got)
	// ASCII names sort ignoring case on every dialect, ahead of the non-ASCII ones; names that differ in case only
	// keep upload (id) order: "Alpha" was stored before "alpha".
	if !slices.Equal(order[:3], []string{"Alpha", "alpha", "beta"}) {
		t.Errorf("ASCII part = %v, want [Alpha alpha beta]", order[:3])
	}
	if got[0].ID >= got[1].ID {
		t.Errorf("ids of Alpha and alpha = %d, %d; want the id order", got[0].ID, got[1].ID)
	}
	// Non-ASCII names compare bytewise on both dialects: lower() maps ASCII only in SQLite, and in Postgres over the
	// COLLATE "C" name column.
	if want := []string{"Alpha", "alpha", "beta", "Ёж", "ёлка"}; !slices.Equal(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}

	// Pages of one name apiece follow the same order: the cursor goes on after the last name.
	var paged []string
	after := ""
	for range 5 {
		page, more, err := s.List(ctx, ListQuery{SiteID: 1, Sort: SortName, Limit: 1, After: after})
		if err != nil {
			t.Fatal(err)
		}
		paged = append(paged, names(page)...)
		if !more {
			break
		}
		after = page[0].Cursor()
	}
	if !slices.Equal(paged, order) {
		t.Errorf("paged = %v, want %v", paged, order)
	}

	// A search ignores case: "ALP" finds "Alpha" and "alpha".
	found, _, err := s.List(ctx, ListQuery{SiteID: 1, Q: "ALP"})
	if err != nil {
		t.Fatal(err)
	}
	// Newest first, the default order.
	if !slices.Equal(names(found), []string{"alpha", "Alpha"}) {
		t.Errorf("search ALP = %v, want [alpha Alpha]", names(found))
	}
	// A non-ASCII name is found as written; its other case is another name, as on SQLite.
	for q, want := range map[string][]string{"Ёж": {"Ёж"}, "ёлка": {"ёлка"}, "ёж": nil} {
		found, _, err := s.List(ctx, ListQuery{SiteID: 1, Q: q})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(names(found), want) {
			t.Errorf("search %s = %v, want %v", q, names(found), want)
		}
	}
}
