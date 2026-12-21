package media

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// maxSafeName is the longest safe name, in characters.
const maxSafeName = 120

// maxExt is the longest extension SafeName keeps apart from the stem when it cuts a long name.
const maxExt = 10

// SafeName is the file name used in URLs and storage keys: the last path part of name, composed (NFC),
// keeping letters, marks and digits of any script and ".-_", with white space turned into "-" and
// everything else dropped. It is at most 120 characters, the extension kept, and never empty ("file").
// The display name stays the original.
func SafeName(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = norm.NFC.String(name)
	stem, ext := name, ""
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		if e := clean(name[i+1:]); e != "" && e == name[i+1:] && utf8.RuneCountInString(e) <= maxExt && isWord(e) {
			stem, ext = name[:i], "."+e
		}
	}
	stem = clean(stem)
	if stem == "" {
		stem = "file"
	}
	if room := maxSafeName - utf8.RuneCountInString(ext); utf8.RuneCountInString(stem) > room {
		stem = strings.TrimRight(string([]rune(stem)[:room]), ".-")
	}
	return stem + ext
}

// clean keeps letters, marks, digits and ".-_", turns runs of white space and "-" into one "-", and trims
// "." and "-" from both ends.
func clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsSpace(r) || r == '-':
			if !strings.HasSuffix(b.String(), "-") {
				b.WriteByte('-')
			}
		case unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) || r == '.' || r == '_':
			b.WriteRune(r)
		}
	}
	return strings.Trim(b.String(), ".-")
}

func isWord(s string) bool {
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// attrChar are the bytes RFC 5987 lets through unencoded in an ext-value.
func attrChar(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("!#$&+-.^_`|~", c) >= 0
}

// ContentDisposition is the header value naming the file in UTF-8 (RFC 6266 with an RFC 5987 filename*),
// for a disposition such as "inline" or "attachment". An empty name is "file".
func ContentDisposition(disposition, name string) string {
	if name == "" {
		name = "file"
	}
	var b strings.Builder
	b.WriteString(disposition)
	b.WriteString("; filename*=UTF-8''")
	for i := 0; i < len(name); i++ {
		if c := name[i]; attrChar(c) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
