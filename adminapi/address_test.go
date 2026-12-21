package adminapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"openholm.com/core/module"
)

// addrColl is a fake collection with addresses: "/blog/<slug>", none for the slug "nowhere".
type addrColl struct{ *fakeColl }

func (addrColl) Addresses(_ context.Context, _ int64, es []module.Entry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		if e.Slug != "nowhere" {
			out[i] = "/blog/" + e.Slug
		}
	}
	return out
}

func (addrColl) AddressBase() string { return "/blog/" }

// newAddrEnv is a collection env whose pages.page has addresses, no preview and no blocks.
func newAddrEnv(t *testing.T) *collEnv {
	return newCollEnvWith(t, func(d *module.CollectionDef) {
		d.Impl = addrColl{d.Impl.(*fakeColl)}
		d.Preview, d.Blocks = nil, nil
	})
}

// TestEntryAddresses: list rows, one entry and the trash carry the entry's public path with the language prefix the
// site uses; a type without an Addresser, and an entry it gives none, carry "".
func TestEntryAddresses(t *testing.T) {
	c := newAddrEnv(t)
	c.seed()
	c.put(module.Entry{ID: "pro-uk", DocID: "pro", SiteID: c.s1.ID, Locale: "uk", Slug: "pro", Status: "draft", Fields: json.RawMessage(`{"title":"Про"}`)})
	c.put(module.Entry{ID: "nowhere", SiteID: c.s1.ID, Locale: "en", Slug: "nowhere", Status: "draft", Fields: json.RawMessage(`{"title":"N"}`)})

	rec := c.do("GET", c.path(""), nil, withCookie(c.cookies["editor"]))
	if rec.Code != 200 {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	var rows []struct{ ID, Address string }
	decode(t, rec, &rows)
	got := map[string]string{}
	for _, r := range rows {
		got[r.ID] = r.Address
	}
	for id, want := range map[string]string{"draft-own": "/blog/draft-own", "pro-uk": "/uk/blog/pro", "nowhere": ""} {
		if got[id] != want {
			t.Errorf("list address of %s = %q, want %q", id, got[id], want)
		}
	}

	rec = c.do("GET", c.path("/pro-uk"), nil, withCookie(c.cookies["editor"]))
	var one struct{ Address string }
	decode(t, rec, &one)
	if one.Address != "/uk/blog/pro" {
		t.Errorf("entry address = %q, want /uk/blog/pro", one.Address)
	}

	c.trashDelete("editor", "/draft-other?version=v1")
	rec = c.do("GET", c.tpath(""), nil, withCookie(c.cookies["editor"]))
	if !strings.Contains(rec.Body.String(), `"address":"/blog/draft-other"`) {
		t.Errorf("trash entry has no address: %s", rec.Body)
	}

	// Without an Addresser: the key is there, empty.
	plain := newCollEnv(t)
	plain.seed()
	rec = plain.do("GET", plain.path("/draft-own"), nil, withCookie(plain.cookies["editor"]))
	if !strings.Contains(rec.Body.String(), `"address":""`) {
		t.Errorf("entry of a type without addresses: %s", rec.Body)
	}
}

// TestManifestPreviewBlocksAddressBase: collections[].preview, .hasBlocks and .addressBase follow the type's
// declaration.
func TestManifestPreviewBlocksAddressBase(t *testing.T) {
	type flags struct {
		Preview     bool   `json:"preview"`
		HasBlocks   bool   `json:"hasBlocks"`
		AddressBase string `json:"addressBase"`
	}
	read := func(c *collEnv) flags {
		rec := c.do("GET", fmt.Sprintf("/sites/%d/manifest", c.s1.ID), nil, withCookie(c.cookies["editor"]))
		var m struct{ Collections map[string]flags }
		decode(t, rec, &m)
		return m.Collections["pages.page"]
	}
	if got := read(newCollEnv(t)); got != (flags{Preview: true, HasBlocks: true}) {
		t.Errorf("pages with a preview and blocks = %+v", got)
	}
	if got := read(newAddrEnv(t)); got != (flags{AddressBase: "/blog/"}) {
		t.Errorf("a type without preview and blocks, with addresses = %+v", got)
	}
}
