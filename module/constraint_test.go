package module

import (
	"strings"
	"testing"
)

func TestParseConstraint(t *testing.T) {
	cases := []struct {
		in    string
		allow []string
		deny  []string
	}{
		{">=0.1.0", []string{"0.1.0", "0.9.0", "3.0.0"}, []string{"0.0.9"}},
		{"<1.0.0", []string{"0.9.9"}, []string{"1.0.0", "1.2.0"}},
		{"^2.1", []string{"2.1.0", "2.9.9"}, []string{"3.0.0", "2.0.9"}},
		{"^2.1.3", []string{"2.1.3", "2.5.0"}, []string{"2.1.2", "3.0.0"}},
		{"^0.3", []string{"0.3.0", "0.3.5"}, []string{"0.4.0", "0.2.9"}},
		{"^0.3.5", []string{"0.3.5", "0.3.9"}, []string{"0.3.4", "0.4.0"}},
		{">=1.2.0 <2.0.0", []string{"1.2.0", "1.9.9"}, []string{"1.1.9", "2.0.0"}},
		{"  >=1.2.0   <2.0.0 ", []string{"1.5.0"}, []string{"2.0.0"}},
	}
	for _, c := range cases {
		got, err := ParseConstraint(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if got.String() != c.in {
			t.Errorf("%q: String() = %q", c.in, got.String())
		}
		for _, v := range c.allow {
			if !got.Allows(v) {
				t.Errorf("%q should allow %s", c.in, v)
			}
		}
		for _, v := range c.deny {
			if got.Allows(v) {
				t.Errorf("%q should not allow %s", c.in, v)
			}
		}
	}

	bad := []struct{ in, term string }{
		{"~1", "~1"},
		{"", ""},
		{"   ", ""},
		{">=1.0", ">=1.0"},
		{">=1.2.0 ~1", "~1"},
		{"^1", "^1"},
		{"^1.2.3.4", "^1.2.3.4"},
		{"^a.b", "^a.b"},
		{"<=1.0.0", "<=1.0.0"},
		{"1.0.0", "1.0.0"},
	}
	for _, c := range bad {
		_, err := ParseConstraint(c.in)
		if err == nil {
			t.Errorf("%q: want error", c.in)
			continue
		}
		if c.term != "" && !strings.Contains(err.Error(), `"`+c.term+`"`) {
			t.Errorf("%q: error %q does not name term %q", c.in, err, c.term)
		}
	}
}

func TestConstraintAllowsInvalidVersion(t *testing.T) {
	c, _ := ParseConstraint(">=0.1.0")
	if c.Allows("1.0") || c.Allows("") {
		t.Error("invalid version must not be allowed")
	}
}
