package media

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"strconv"
)

var (
	pdfRootRef  = regexp.MustCompile(`/Root\s+(\d{1,9})\s+(\d{1,5})\s+R`)
	pdfPagesRef = regexp.MustCompile(`/Pages\s+(\d{1,9})\s+(\d{1,5})\s+R`)
	pdfCountRe  = regexp.MustCompile(`/Count\s+(\d{1,7})\b`)
)

// pdfPages reads the page count of a PDF, best effort: the root named last (by the last trailer or
// cross-reference stream, so incremental updates count), its /Pages object, that object's /Count. A file
// whose catalog or page tree sits in a compressed object stream, or anything malformed, is 0 (unknown).
func pdfPages(b []byte) int {
	roots := pdfRootRef.FindAllSubmatch(b, -1)
	if len(roots) == 0 {
		return 0
	}
	root := roots[len(roots)-1]
	cat := pdfObject(b, root[1], root[2])
	m := pdfPagesRef.FindSubmatch(cat)
	if m == nil {
		return 0
	}
	c := pdfCountRe.FindSubmatch(pdfObject(b, m[1], m[2]))
	if c == nil {
		return 0
	}
	n, _ := strconv.Atoi(string(c[1]))
	return n
}

// pdfObject returns the body of the last definition of object num gen, up to its endobj; nil when absent.
func pdfObject(b, num, gen []byte) []byte {
	re := regexp.MustCompile(`(?:^|\D)` + string(num) + `\s+` + string(gen) + `\s+obj\b`)
	locs := re.FindAllIndex(b, -1)
	if len(locs) == 0 {
		return nil
	}
	body := b[locs[len(locs)-1][1]:]
	if end := bytes.Index(body, []byte("endobj")); end >= 0 {
		body = body[:end]
	}
	return body
}

// processPDF reads the page count of a spooled PDF upload in the image slot, so a 32 MB read does not pile
// up beside an image decode.
func (s *Store) processPDF(ctx context.Context, f *os.File, size int64) (int, error) {
	release, err := s.acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	raw, err := readAll(f, size)
	if err != nil {
		return 0, err
	}
	return pdfPages(raw), nil
}
