// Package slug makes URL slugs from titles. One table serves every module, so a title gets the same address everywhere.
package slug

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// translit spells Ukrainian (and Russian) letters in Latin for an address, after the Ukrainian national system.
var translit = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "h", 'ґ': "g", 'д': "d", 'е': "e", 'є': "ie", 'ж': "zh", 'з': "z", 'и': "y",
	'і': "i", 'ї': "i", 'й': "i", 'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s",
	'т': "t", 'у': "u", 'ф': "f", 'х': "kh", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "shch", 'ь': "", 'ю': "iu",
	'я': "ia", 'ё': "io", 'ы': "y", 'э': "e", 'ъ': "", '\'': "", '’': "", 'ʼ': "",
}

// Make returns the address of title: Cyrillic in Latin, accents dropped, lower case, any other run of characters one
// hyphen, no hyphen at either end, at most max characters (max <= 0: no limit). It returns "" when nothing is left, so
// the caller picks its own fallback.
func Make(title string, max int) string {
	var spelled strings.Builder
	for _, r := range strings.ToLower(title) {
		if s, ok := translit[r]; ok {
			spelled.WriteString(s)
		} else {
			spelled.WriteRune(r)
		}
	}
	var out strings.Builder
	dash := false
	for _, r := range norm.NFKD.String(spelled.String()) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			if dash && out.Len() > 0 {
				out.WriteByte('-')
			}
			dash = false
			out.WriteRune(r)
		default:
			dash = true
		}
	}
	s := out.String() // ASCII only: bytes are characters
	if max > 0 && len(s) > max {
		s = strings.TrimRight(s[:max], "-")
	}
	return s
}
