package module

import "testing"

func TestImagePageEager(t *testing.T) {
	// The first image of a page is eager, the rest lazy; a marked one is always eager.
	var p ImagePage
	if !p.Eager(false) || p.Eager(false) || !p.Eager(true) || p.Eager(false) {
		t.Error("unmarked page: want eager, lazy, eager (marked), lazy")
	}
	// A page that marks its main image gives no first-image priority.
	var q ImagePage
	q.MarkLCP()
	if q.Eager(false) || !q.Eager(true) {
		t.Error("marked page: want lazy, eager (marked)")
	}
	// Outside a request only the mark counts.
	var none *ImagePage
	none.MarkLCP()
	if none.Eager(false) || !none.Eager(true) {
		t.Error("nil page")
	}
}

func TestImagePageFragment(t *testing.T) {
	// Inside a cached fragment only the mark counts, and the page's first image is still to come.
	var p ImagePage
	p.EnterFragment()
	p.EnterFragment()
	if p.Eager(false) || !p.Eager(true) {
		t.Error("in a fragment: want lazy, eager (marked)")
	}
	p.LeaveFragment()
	if p.Eager(false) {
		t.Error("nested fragment: want lazy")
	}
	p.LeaveFragment()
	p.LeaveFragment() // one too many is harmless
	if !p.Eager(false) || p.Eager(false) {
		t.Error("after the fragment: want eager (first), lazy")
	}
	var none *ImagePage
	none.EnterFragment()
	none.LeaveFragment()
}

func TestMediaRefSrcAndPicture(t *testing.T) {
	r := &MediaRef{MediaInfo: MediaInfo{Kind: "image", URL: "/_media/x/a.png", Width: 10, Height: 5}}
	if got := r.Src("any"); got != (MediaVariant{URL: "/_media/x/a.png", Width: 10, Height: 5}) || !r.Picture() {
		t.Errorf("by hand: %+v", got)
	}
	r.Srcset = func(p string) (MediaSrcset, bool) {
		if p != "card" {
			return MediaSrcset{}, false
		}
		return MediaSrcset{Src: MediaVariant{URL: "/v/400", Width: 400, Height: 200}}, true
	}
	if got := r.Src("card"); got.URL != "/v/400" || got.Width != 400 {
		t.Errorf("card: %+v", got)
	}
	if got := r.Src("nope"); got != (MediaVariant{}) {
		t.Errorf("unknown preset: %+v", got)
	}
	var none *MediaRef
	if none.Picture() || none.Src("card") != (MediaVariant{}) {
		t.Error("nil ref")
	}
	if (&MediaRef{MediaInfo: MediaInfo{Kind: "video"}}).Picture() {
		t.Error("a video is not a picture")
	}
}
