package version

import (
	"testing"

	"golang.org/x/mod/semver"
)

func TestVersionIsSemver(t *testing.T) {
	if semver.Canonical("v"+Version) != "v"+Version {
		t.Fatalf("Version = %q, want MAJOR.MINOR.PATCH without v", Version)
	}
}
