package module

import (
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/mod/semver"
)

// Constraint is a parsed version requirement: space-separated terms, all of which must hold.
//
// Terms: ">=X.Y.Z", "<X.Y.Z", "^X.Y" or "^X.Y.Z". ^X.Y.Z means ">=X.Y.Z <(X+1).0.0"; for X = 0 it means
// ">=0.Y.Z <0.(Y+1).0". ^X.Y is ^X.Y.0.
type Constraint struct {
	src   string
	terms []constraintTerm
}

// constraintTerm is one bound; lower and upper are semver with "v", empty when the bound is absent.
type constraintTerm struct {
	lower string // inclusive
	upper string // exclusive
}

// ParseConstraint parses s; the error names the first bad term.
func ParseConstraint(s string) (Constraint, error) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return Constraint{}, fmt.Errorf("empty constraint")
	}
	c := Constraint{src: s}
	for _, f := range fields {
		t, err := parseTerm(f)
		if err != nil {
			return Constraint{}, err
		}
		c.terms = append(c.terms, t)
	}
	return c, nil
}

func parseTerm(f string) (constraintTerm, error) {
	switch {
	case strings.HasPrefix(f, ">="):
		v := f[2:]
		if !validVersion(v) {
			return constraintTerm{}, fmt.Errorf("term %q: want >=X.Y.Z", f)
		}
		return constraintTerm{lower: "v" + v}, nil
	case strings.HasPrefix(f, "<"):
		v := f[1:]
		if !validVersion(v) {
			return constraintTerm{}, fmt.Errorf("term %q: want <X.Y.Z", f)
		}
		return constraintTerm{upper: "v" + v}, nil
	case strings.HasPrefix(f, "^"):
		parts := strings.Split(f[1:], ".")
		if len(parts) != 2 && len(parts) != 3 {
			return constraintTerm{}, fmt.Errorf("term %q: want ^X.Y or ^X.Y.Z", f)
		}
		nums := make([]int, 3)
		for i, p := range parts {
			n, err := strconv.Atoi(p)
			if err != nil || n < 0 || strconv.Itoa(n) != p {
				return constraintTerm{}, fmt.Errorf("term %q: want ^X.Y or ^X.Y.Z", f)
			}
			nums[i] = n
		}
		lower := fmt.Sprintf("v%d.%d.%d", nums[0], nums[1], nums[2])
		upper := fmt.Sprintf("v%d.0.0", nums[0]+1)
		if nums[0] == 0 {
			upper = fmt.Sprintf("v0.%d.0", nums[1]+1)
		}
		return constraintTerm{lower: lower, upper: upper}, nil
	}
	return constraintTerm{}, fmt.Errorf("term %q: want >=X.Y.Z, <X.Y.Z or ^X.Y[.Z]", f)
}

// Allows reports whether version (semver without "v") satisfies every term; an invalid version is never allowed.
func (c Constraint) Allows(version string) bool {
	if !validVersion(version) {
		return false
	}
	v := "v" + version
	for _, t := range c.terms {
		if t.lower != "" && semver.Compare(v, t.lower) < 0 {
			return false
		}
		if t.upper != "" && semver.Compare(v, t.upper) >= 0 {
			return false
		}
	}
	return true
}

// String returns the constraint as written.
func (c Constraint) String() string { return c.src }
