package media

import (
	"bytes"
	"fmt"
	"testing"
)

// pdfOf writes a classic PDF with n pages: catalog 1, page tree 2, pages 3…, an xref table and a trailer.
func pdfOf(n int) []byte {
	var b bytes.Buffer
	var offs []int
	obj := func(body string) {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offs), body)
	}
	b.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	kids := ""
	for i := range n {
		kids += fmt.Sprintf("%d 0 R ", 3+i)
	}
	obj(fmt.Sprintf("<< /Type /Pages /Kids [ %s] /Count %d >>", kids, n))
	for range n {
		obj("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>")
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	return b.Bytes()
}

func TestPDFPageCount(t *testing.T) {
	if got := pdfPages(pdfOf(4)); got != 4 {
		t.Errorf("4-page PDF: %d pages", got)
	}
	// An incremental update redefines the page tree; the last trailer's root counts.
	upd := append(pdfOf(4), []byte("2 0 obj\n<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>\nendobj\n"+
		"xref\n2 1\n0000000000 00000 n \ntrailer\n<< /Size 7 /Root 1 0 R /Prev 9 >>\nstartxref\n0\n%%EOF\n")...)
	if got := pdfPages(upd); got != 3 {
		t.Errorf("updated PDF: %d pages, want 3", got)
	}
	// An xref stream (PDF 1.5) names the root in its dictionary instead of a trailer.
	xs := []byte("%PDF-1.5\n1 0 obj <</Type/Catalog/Pages 7 0 R>> endobj\n7 0 obj <</Type/Pages/Count 12/Kids[]>> endobj\n" +
		"9 0 obj <</Type/XRef/Size 10/Root 1 0 R/W[1 2 1]/Length 0>>stream\nendstream endobj\nstartxref\n0\n%%EOF")
	if got := pdfPages(xs); got != 12 {
		t.Errorf("xref-stream PDF: %d pages, want 12", got)
	}
	for _, bad := range []string{"%PDF-1.4\nnothing here", "%PDF-1.4\ntrailer << /Root 1 0 R >>", "%PDF-1.4\n1 0 obj << /Pages 1 0 R >> endobj trailer << /Root 1 0 R >>"} {
		if got := pdfPages([]byte(bad)); got != 0 {
			t.Errorf("%q: %d pages, want 0", bad, got)
		}
	}
}

func TestUploadPDF(t *testing.T) {
	s, _ := tempStore(t)
	body := pdfOf(4)
	it, err := upload(s, "Report.pdf", body)
	if err != nil {
		t.Fatal(err)
	}
	if it.Kind != KindPDF || it.MIME != "application/pdf" || it.Pages != 4 || !bytes.Equal(stored(t, s, it), body) {
		t.Errorf("item %+v", it)
	}
}
