package media

import (
	"context"
	"image/color"
	"net/url"
	"path"
	"strings"
	"testing"

	"openholm.com/core/theme"
)

// recordVariant records the variant of it through p at size and returns its object key.
func recordVariant(t *testing.T, s *Store, it Item, p theme.Preset, size int) string {
	t.Helper()
	name := presetDir(p) + "/" + variantName(it.source(nil), p, size)
	key := "1/v/" + it.PID + "/" + strings.TrimSuffix(name, ".webp") + "-0a0b0c0d.webp"
	if _, err := s.db.Exec(`INSERT INTO core_media_variants (media_id, name, object_key) VALUES (?, ?, ?)`, it.ID, name, key); err != nil {
		t.Fatal(err)
	}
	return key
}

func publicOf(t *testing.T, s *Store, it Item) Public {
	t.Helper()
	pub, err := s.PublicOf(context.Background(), it)
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

// The recorded sizes have public addresses, the others the core's; a dark pair mixes too.
func TestItemSetMixes(t *testing.T) {
	s, _, _ := remoteVariantStore(t)
	card := preset(t, "fit 400x webp q75")
	it := photoItem(t, s)
	dark := mustUpload(t, s, "dark.png", pngOf(t, 1000, 700, color.NRGBA{5, 5, 5, 255}))
	keys := map[int]string{400: recordVariant(t, s, it, card, 400), 800: recordVariant(t, s, it, card, 800)}

	set := ItemSet(it, "card", card, publicOf(t, s, it))
	if len(set.Srcset) != 4 {
		t.Fatalf("srcset = %+v", set.Srcset)
	}
	for i, size := range []int{200, 400, 600, 800} {
		want := it.VariantURL("card", card, size)
		if keys[size] != "" {
			want = testBase + "/" + keys[size]
		}
		if set.Srcset[i].URL != want || set.Srcset[i].Width != size {
			t.Errorf("srcset[%d] = %+v, want %s", i, set.Srcset[i], want)
		}
	}
	if set.Src != set.Srcset[1] || !strings.HasPrefix(set.Src.URL, testBase+"/1/v/") {
		t.Errorf("src = %+v", set.Src)
	}

	ds := ItemSet(dark, "card", card, publicOf(t, s, dark))
	html := string(ImgHTML(set, &ds, ImgAttrs{}))
	if !strings.Contains(html, `srcset="/_media/`+dark.PID+`/v/card/200.`) || !strings.Contains(html, ` src="`+testBase+"/"+keys[400]+`"`) ||
		!strings.Contains(html, testBase+"/"+keys[800]+` 800w"`) {
		t.Errorf("dark pair: %s", html)
	}

	// Another focal point names other variants: none of them is recorded.
	moved := it
	moved.FocalX = 0.1
	for _, v := range ItemSet(moved, "card", card, publicOf(t, s, moved)).Srcset {
		if !strings.HasPrefix(v.URL, "/_media/") {
			t.Errorf("a stale variant is printed: %s", v.URL)
		}
	}
}

func TestPublicOriginalEscapes(t *testing.T) {
	s, _, _ := remoteVariantStore(t)
	it := mustUpload(t, s, "Фото 1.png", pngOf(t, 40, 30, color.NRGBA{10, 120, 200, 255}))
	logo := mustUpload(t, s, "Лого.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><circle cx="32" cy="32" r="30"/></svg>`))
	for _, it := range []Item{it, logo} {
		got := it.URL(publicOf(t, s, it))
		u, err := url.Parse(got)
		if err != nil || !strings.HasPrefix(got, testBase+"/") || u.Path != "/openholm/"+it.StorageKey {
			t.Errorf("%s: %s decodes to %q, want %q", it.Name, got, u.Path, "/openholm/"+it.StorageKey)
		}
		for i := 0; i < len(got); i++ {
			if got[i] <= ' ' || got[i] > '~' {
				t.Fatalf("not escaped: %s", got)
			}
		}
		if it.URL(Public{}) != it.Path() {
			t.Errorf("without a public address: %s", it.URL(Public{}))
		}
	}
	if set := ItemSet(logo, "card", preset(t, "fit 400x webp q75"), publicOf(t, s, logo)); set.Src.URL != logo.URL(publicOf(t, s, logo)) || len(set.Srcset) != 0 {
		t.Errorf("svg set = %+v", set)
	}
	// A key never holds these today; the address would still be right.
	odd := logo
	odd.StorageKey = `1/2026/11/a b?c#d%e+f,"g".svg`
	if u, err := url.Parse(odd.URL(publicOf(t, s, odd))); err != nil || u.Path != "/openholm/"+odd.StorageKey || u.RawQuery != "" || u.Fragment != "" {
		t.Errorf("odd key: %v, %v", u, err)
	}
}

// An image with variants prints variants, never its original, whatever is uploaded.
func TestRasterOriginalNotPrintedWhenVariants(t *testing.T) {
	s, _, _ := remoteVariantStore(t)
	card := preset(t, "fit 400x webp q75")
	it := photoItem(t, s)
	pub := publicOf(t, s, it)
	if pub.Original == "" || len(pub.Variants) != 0 {
		t.Fatalf("public = %+v", pub)
	}
	set := ItemSet(it, "card", card, pub)
	for _, v := range append(set.Srcset, set.Src) {
		if v.URL == pub.Original || path.Ext(v.URL) != ".webp" {
			t.Errorf("printed %s", v.URL)
		}
	}
}

// Without a public URL, with storage local and in the trash nothing is public, recorded variants included.
func TestPublicOfNone(t *testing.T) {
	s, _, _ := remoteVariantStore(t)
	it := photoItem(t, s)
	recordVariant(t, s, it, preset(t, "fit 400x webp q75"), 400)
	none := func(what string, it Item) {
		t.Helper()
		if pub := publicOf(t, s, it); pub.Original != "" || len(pub.Variants) != 0 {
			t.Errorf("%s: %+v", what, pub)
		}
	}
	if pub := publicOf(t, s, it); pub.Original == "" || len(pub.Variants) != 1 {
		t.Fatalf("public = %+v", pub)
	}
	trashed := it
	trashed.TrashedAt = s.now()
	none("trashed", trashed)
	s.SetRemote("")
	none("no public URL", it)
	s.remote, s.publicBase = false, testBase
	none("local", it)

	s.SetRemote(testBase)
	if _, err := s.db.Exec(`DROP TABLE core_media_variants`); err != nil {
		t.Fatal(err)
	}
	if pub, err := s.PublicOf(context.Background(), it); err == nil || pub.Original != "" || pub.Variants != nil {
		t.Errorf("database down: %+v, %v", pub, err)
	}
}
