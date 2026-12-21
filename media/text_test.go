package media

import (
	"context"
	"image/color"
	"maps"
	"testing"
)

// A file in the trash lends no default alt: a use of it shows "File deleted", not the deleted file's text.
func TestDefaultAltsSkipsTrashed(t *testing.T) {
	s, b, _ := newStore(t)
	ctx := context.Background()
	live, err := upload(s, "live.png", pngOf(t, 4, 3, color.White))
	if err != nil {
		t.Fatal(err)
	}
	gone, err := upload(s, "gone.png", pngOf(t, 4, 3, color.Black))
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range []Item{live, gone} {
		if _, err := b.ExecContext(ctx, `INSERT INTO core_media_text (media_id, locale, alt) VALUES (?, 'en', ?)`, it.ID, "alt of "+it.PID); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Trash(ctx, 1, gone.PID); err != nil {
		t.Fatal(err)
	}
	got, err := s.DefaultAltsIn(ctx, 1, "en", []string{live.PID, gone.PID})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{live.PID: "alt of " + live.PID}; !maps.Equal(got, want) {
		t.Errorf("DefaultAltsIn = %v, want %v", got, want)
	}
}
