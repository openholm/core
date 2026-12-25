package module

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/mod/semver"

	"openholm.com/core/version"
)

var nameRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// reservedName is the core's migration owner and table prefix; no module may use it.
const reservedName = "core"

// adminSDKName is the requirement key for the admin SDK a module's admin extension is built against
// (version.AdminSDK). No module can have it as a name: names have no "-".
const adminSDKName = "admin-sdk"

// validVersion reports whether v is a full MAJOR.MINOR.PATCH[-pre] version without "v".
func validVersion(v string) bool {
	return semver.Canonical("v"+v) == "v"+v
}

// Order validates mods and returns them with dependencies before dependents,
// otherwise keeping input order.
func Order(mods []Module) ([]Module, error) {
	infos := make([]Info, len(mods))
	byName := make(map[string]int, len(mods))
	pkgOf := make(map[string]string, len(mods)) // module name -> Go import path of its type
	for i, m := range mods {
		info := m.Info()
		if !nameRe.MatchString(info.Name) {
			return nil, fmt.Errorf("invalid module name %q", info.Name)
		}
		if info.Name == reservedName {
			return nil, fmt.Errorf("module name %q is reserved", info.Name)
		}
		if _, dup := byName[info.Name]; dup {
			return nil, fmt.Errorf("duplicate module %q: %s and %s", info.Name, pkgOf[info.Name], pkgPath(m))
		}
		if !validVersion(info.Version) {
			return nil, fmt.Errorf("module %q has invalid version %q", info.Name, info.Version)
		}
		infos[i] = info
		byName[info.Name] = i
		pkgOf[info.Name] = pkgPath(m)
	}

	// deps[i] holds indexes of modules that module i requires.
	deps := make([][]int, len(mods))
	for i, info := range infos {
		reqs := make([]string, 0, len(info.Requires))
		for dep := range info.Requires {
			reqs = append(reqs, dep)
		}
		sort.Strings(reqs)
		for _, dep := range reqs {
			constraint := info.Requires[dep]
			c, err := ParseConstraint(constraint)
			if err != nil {
				return nil, fmt.Errorf("module %q requires %q with invalid constraint %q: %v", info.Name, dep, constraint, err)
			}
			if dep == reservedName || dep == adminSDKName {
				have := version.Version
				if dep == adminSDKName {
					have = version.AdminSDK
				}
				if !c.Allows(have) {
					return nil, fmt.Errorf("module %q requires %q %s, but the build has %s", info.Name, dep, constraint, have)
				}
				continue
			}
			j, found := byName[dep]
			if !found {
				return nil, fmt.Errorf("module %q requires %q %s, which is not in the build", info.Name, dep, constraint)
			}
			if !c.Allows(infos[j].Version) {
				return nil, fmt.Errorf("module %q requires %q %s, but the build has %s", info.Name, dep, constraint, infos[j].Version)
			}
			deps[i] = append(deps[i], j)
		}
	}

	// Repeatedly emit the first module (input order) whose deps are all emitted.
	out := make([]Module, 0, len(mods))
	done := make([]bool, len(mods))
	for len(out) < len(mods) {
		progressed := false
		for i := range mods {
			if done[i] || !allDone(deps[i], done) {
				continue
			}
			done[i] = true
			out = append(out, mods[i])
			progressed = true
			break
		}
		if !progressed {
			var stuck []string
			for i := range mods {
				if !done[i] {
					stuck = append(stuck, infos[i].Name)
				}
			}
			return nil, fmt.Errorf("dependency cycle among modules: %s", strings.Join(stuck, ", "))
		}
	}
	return out, nil
}

// pkgPath is the Go import path of the package that defines m's type.
func pkgPath(m Module) string {
	t := reflect.TypeOf(m)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.PkgPath()
}

func allDone(deps []int, done []bool) bool {
	for _, d := range deps {
		if !done[d] {
			return false
		}
	}
	return true
}
