package media

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Replace stamps updated_at and the new size with the byte swap, so a backup pull since the old time
// fetches the new original.
func TestReplaceThenTarSinceOldTime(t *testing.T) {
	s, _, dir := newStore(t)
	ctx := context.Background()
	t0 := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	clock := t0
	s.now = func() time.Time { return clock }
	old, err := upload(s, "a.png", pngOf(t, 4, 3, color.White))
	if err != nil {
		t.Fatal(err)
	}
	clock = t0.Add(time.Hour)
	body := pngOf(t, 8, 6, color.Black)
	nu, err := s.Replace(ctx, 1, old.PID, UploadInput{Name: "b.png", Body: bytes.NewReader(body)})
	if err != nil {
		t.Fatal(err)
	}
	if nu.PID != old.PID || nu.ID != old.ID || nu.SHA256 == old.SHA256 || nu.Width != 8 || nu.Height != 6 ||
		!nu.UpdatedAt.Equal(clock) || nu.StorageKey == old.StorageKey || nu.Name != "b.png" {
		t.Fatalf("replaced = %+v\nold %+v", nu, old)
	}
	got, err := s.Get(ctx, 1, old.PID)
	if err != nil || got.SHA256 != nu.SHA256 || got.Size != nu.Size || !got.UpdatedAt.Equal(clock) {
		t.Fatalf("row = %+v %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(old.StorageKey))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("old original still there: %v", err)
	}

	var out bytes.Buffer
	if err := s.WriteTar(ctx, &out, t0); err != nil {
		t.Fatal(err)
	}
	files, _ := readTar(t, out.Bytes())
	if files[nu.StorageKey] == "" || int64(len(files[nu.StorageKey])) != nu.Size {
		t.Errorf("tar since the old time = %v, want the new original", keysOf(files))
	}
}

func keysOf(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// A file is replaced only by one of its kind (an image may change format); the name, and so the address's
// extension, follow the new file; a trashed file is not replaced at all.
func TestReplaceRefusesOtherKind(t *testing.T) {
	s, _ := tempStore(t)
	ctx := context.Background()
	img, err := upload(s, "a.png", pngOf(t, 4, 3, color.White))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Replace(ctx, 1, img.PID, UploadInput{Name: "x.pdf", Body: bytes.NewReader(pdfOf(1))}); !errors.Is(err, ErrKindMismatch) {
		t.Errorf("image by a PDF: %v, want ErrKindMismatch", err)
	}
	if _, err := s.Replace(ctx, 2, img.PID, UploadInput{Name: "y.png", Body: bytes.NewReader(pngOf(t, 2, 2, color.Black))}); !errors.Is(err, ErrNotFound) {
		t.Errorf("other site: %v, want ErrNotFound", err)
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="4" height="4"/>`)
	if _, err := s.Replace(ctx, 1, img.PID, UploadInput{Name: "x.svg", Body: bytes.NewReader(svg)}); !errors.Is(err, ErrKindMismatch) {
		t.Errorf("image by an SVG: %v, want ErrKindMismatch", err)
	}
	gif := gifOf(t, 2, 2)
	if _, err := s.Replace(ctx, 1, img.PID, UploadInput{Name: "x.gif", Body: bytes.NewReader(gif)}); !errors.Is(err, ErrKindMismatch) {
		t.Errorf("image by a GIF: %v, want ErrKindMismatch", err)
	}
	// PNG by a JPEG: another format of the same kind; the address ends in .jpg.
	it, err := s.Replace(ctx, 1, img.PID, UploadInput{Name: "Фото нове.jpg", Body: bytes.NewReader(jpegOf(t, image.NewRGBA(image.Rect(0, 0, 4, 3))))})
	if err != nil || it.Kind != KindImage || it.MIME != "image/jpeg" || it.Name != "Фото нове.jpg" || it.Path() != "/_media/"+img.PID+"/%D0%A4%D0%BE%D1%82%D0%BE-%D0%BD%D0%BE%D0%B2%D0%B5.jpg" {
		t.Errorf("png by a jpeg: %+v %s %v", it, it.Path(), err)
	}
	pdf, err := upload(s, "cv.pdf", pdfOf(2))
	if err != nil {
		t.Fatal(err)
	}
	if it, err := s.Replace(ctx, 1, pdf.PID, UploadInput{Name: "cv2.pdf", Body: bytes.NewReader(pdfOf(3))}); err != nil || it.Pages != 3 {
		t.Errorf("pdf by a pdf: %+v %v", it, err)
	}
	if _, _, err := s.Trash(ctx, 1, pdf.PID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Replace(ctx, 1, pdf.PID, UploadInput{Name: "cv3.pdf", Body: bytes.NewReader(pdfOf(4))}); !errors.Is(err, ErrTrashed) {
		t.Errorf("trashed: %v, want ErrTrashed", err)
	}
}
