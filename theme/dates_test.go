package theme

import (
	"testing"
	"time"
)

func TestDateTokens(t *testing.T) {
	ts := time.Date(2026, 11, 5, 9, 7, 3, 0, time.UTC)
	for layout, want := range map[string]string{
		"YYYY-MM-DD":       "2026-11-05",
		"YYYY-MM-DD HH:mm": "2026-11-05 09:07",
		"HH:mm:ss":         "09:07:03",
		"DD.MM.YYYY":       "05.11.2026",
		"MM mm":            "11 07", // month and minute differ by case
		"on YYYY!":         "on 2026!",
		"":                 "",
	} {
		if got := FormatDate(ts, layout, time.UTC); got != want {
			t.Errorf("%q = %q, want %q", layout, got, want)
		}
	}
}

func TestDateLongUk(t *testing.T) {
	ts := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	if got := LongDate(ts, "uk", time.UTC); got != "15 листопада 2026" {
		t.Errorf("uk = %q", got)
	}
	if got := LongDate(ts, "en", time.UTC); got != "15 November 2026" {
		t.Errorf("en = %q", got)
	}
	if got := LongDate(ts, "de", time.UTC); got != "15 November 2026" {
		t.Errorf("other locale = %q, want the en form", got)
	}
	if got := LongDate(time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC), "uk", time.UTC); got != "5 січня 2026" {
		t.Errorf("uk day is not padded: %q", got)
	}
}

func TestLocationFallsBackToUTC(t *testing.T) {
	if Location("") != time.UTC || Location("Not/AZone") != time.UTC {
		t.Error("an empty or unknown zone must be UTC")
	}
	if l := Location("Europe/Kyiv"); l.String() != "Europe/Kyiv" {
		t.Errorf("zone = %v", l)
	}
}
