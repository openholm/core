package slug

import (
	"strings"
	"testing"
)

func TestMake(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Про мене", "pro-mene"},
		{"Щоденник: Їжак!", "shchodennyk-izhak"},
		{"Go generics через рік", "go-generics-cherez-rik"},
		{"Ёлка ъ", "iolka"},
		{"Café Crème", "cafe-creme"},
		{"  --- ", ""},
		{"", ""},
	} {
		if got := Make(c.in, 80); got != c.want {
			t.Errorf("Make(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestMakeCutsAtMax(t *testing.T) {
	got := Make(strings.Repeat("ab ", 60), 80)
	if len(got) > 80 || strings.HasSuffix(got, "-") || got == "" {
		t.Errorf("got %q (%d)", got, len(got))
	}
	if got := Make("abc def", 4); got != "abc" {
		t.Errorf("cut at a hyphen: got %q, want %q", got, "abc")
	}
	if got := Make("abcdef", 4); got != "abcd" {
		t.Errorf("got %q, want %q", got, "abcd")
	}
}
