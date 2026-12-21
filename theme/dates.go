package theme

import (
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // zones must resolve on a host without a zoneinfo database
)

// dateTokens are the layout tokens of FormatDate, in the order they are tried (no token is a prefix of a later one).
var dateTokens = []string{"YYYY", "MM", "DD", "HH", "mm", "ss"}

// FormatDate formats t in loc with the house token layout: YYYY MM DD HH mm ss. Any other text is kept as is.
func FormatDate(t time.Time, layout string, loc *time.Location) string {
	t = t.In(loc)
	var sb strings.Builder
	for i := 0; i < len(layout); {
		tok := ""
		for _, c := range dateTokens {
			if strings.HasPrefix(layout[i:], c) {
				tok = c
				break
			}
		}
		if tok == "" {
			sb.WriteByte(layout[i])
			i++
			continue
		}
		i += len(tok)
		switch tok {
		case "YYYY":
			sb.WriteString(pad(t.Year(), 4))
		case "MM":
			sb.WriteString(pad(int(t.Month()), 2))
		case "DD":
			sb.WriteString(pad(t.Day(), 2))
		case "HH":
			sb.WriteString(pad(t.Hour(), 2))
		case "mm":
			sb.WriteString(pad(t.Minute(), 2))
		case "ss":
			sb.WriteString(pad(t.Second(), 2))
		}
	}
	return sb.String()
}

func pad(n, width int) string {
	s := strconv.Itoa(n)
	if len(s) < width {
		s = strings.Repeat("0", width-len(s)) + s
	}
	return s
}

var monthsEN = [12]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}

// monthsUK are the genitive forms, as used after a day number.
var monthsUK = [12]string{"січня", "лютого", "березня", "квітня", "травня", "червня", "липня", "серпня", "вересня", "жовтня", "листопада", "грудня"}

// LongDate is the localised long form of t in loc: "15 November 2026" (en), "15 листопада 2026" (uk). Any other
// locale gets the en form.
func LongDate(t time.Time, locale string, loc *time.Location) string {
	t = t.In(loc)
	months := &monthsEN
	if base, _, _ := strings.Cut(locale, "-"); base == "uk" {
		months = &monthsUK
	}
	return strconv.Itoa(t.Day()) + " " + months[t.Month()-1] + " " + strconv.Itoa(t.Year())
}

var locations sync.Map // IANA name → *time.Location

// Location resolves an IANA zone name; an empty or unknown name is UTC.
func Location(name string) *time.Location {
	if name == "" {
		return time.UTC
	}
	if l, ok := locations.Load(name); ok {
		return l.(*time.Location)
	}
	l, err := time.LoadLocation(name)
	if err != nil {
		l = time.UTC
	}
	locations.Store(name, l)
	return l
}
