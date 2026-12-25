package module

import (
	"reflect"
	"strings"
	"testing"

	"openholm.com/core/version"
)

type fake struct{ info Info }

func (f fake) Info() Info               { return f.info }
func (f fake) Register(Registrar) error { return nil }

func mod(name, version string, requires map[string]string) Module {
	return fake{Info{Name: name, Version: version, Requires: requires}}
}

func names(mods []Module) []string {
	var out []string
	for _, m := range mods {
		out = append(out, m.Info().Name)
	}
	return out
}

func TestOrderPutsDependenciesFirst(t *testing.T) {
	in := []Module{
		mod("pages", "0.1.0", map[string]string{"content": ">=0.1.0"}),
		mod("content", "0.1.0", map[string]string{"blocks": ">=0.1.0"}),
		mod("blocks", "0.1.0", nil),
	}
	got, err := Order(in)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"blocks", "content", "pages"}
	if !reflect.DeepEqual(names(got), want) {
		t.Fatalf("got %v, want %v", names(got), want)
	}
}

func TestOrderKeepsInputOrderOtherwise(t *testing.T) {
	in := []Module{
		mod("c", "0.1.0", nil),
		mod("a", "0.1.0", nil),
		mod("b", "0.1.0", map[string]string{"c": ">=0.1.0"}),
	}
	got, err := Order(in)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"c", "a", "b"}
	if !reflect.DeepEqual(names(got), want) {
		t.Fatalf("got %v, want %v", names(got), want)
	}
}

func TestOrderMissingDependency(t *testing.T) {
	_, err := Order([]Module{mod("pages", "0.1.0", map[string]string{"content": ">=0.1.0"})})
	want := `module "pages" requires "content" >=0.1.0, which is not in the build`
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
}

func TestOrderTooOldDependency(t *testing.T) {
	_, err := Order([]Module{
		mod("content", "0.1.0", nil),
		mod("pages", "0.1.0", map[string]string{"content": ">=0.2.0"}),
	})
	want := `module "pages" requires "content" >=0.2.0, but the build has 0.1.0`
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
}

func TestOrderCycle(t *testing.T) {
	_, err := Order([]Module{
		mod("a", "0.1.0", map[string]string{"b": ">=0.1.0"}),
		mod("b", "0.1.0", map[string]string{"a": ">=0.1.0"}),
	})
	if err == nil || !strings.Contains(err.Error(), "dependency cycle") {
		t.Fatalf("got %v, want dependency cycle error", err)
	}
}

func TestOrderDuplicateAndBadNames(t *testing.T) {
	if _, err := Order([]Module{mod("a", "0.1.0", nil), mod("a", "0.1.0", nil)}); err == nil {
		t.Error("duplicate name: want error")
	}
	if _, err := Order([]Module{mod("Bad", "0.1.0", nil)}); err == nil {
		t.Error("bad name: want error")
	}
	if _, err := Order([]Module{mod("a", "1.0", nil)}); err == nil {
		t.Error("bad version: want error")
	}
	_, err := Order([]Module{
		mod("a", "0.1.0", nil),
		mod("b", "0.1.0", map[string]string{"a": "~1.0"}),
	})
	if err == nil || !strings.Contains(err.Error(), "invalid constraint") {
		t.Fatalf("got %v, want invalid constraint error", err)
	}
}

func TestOrderReservesCoreName(t *testing.T) {
	_, err := Order([]Module{mod("core", "0.1.0", nil)})
	if err == nil || !strings.Contains(err.Error(), `module name "core" is reserved`) {
		t.Fatalf("got %v, want reserved name error", err)
	}
}

func TestOrderCoreRequirement(t *testing.T) {
	if _, err := Order([]Module{mod("a", "0.1.0", map[string]string{"core": "^0.1"})}); err != nil {
		t.Fatalf("^0.1 against core %s: %v", version.Version, err)
	}
	_, err := Order([]Module{mod("a", "0.1.0", map[string]string{"core": ">=9.0.0"})})
	want := `module "a" requires "core" >=9.0.0, but the build has ` + version.Version
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
	_, err = Order([]Module{mod("a", "0.1.0", map[string]string{"core": "~1"})})
	if err == nil || !strings.Contains(err.Error(), `module "a" requires "core" with invalid constraint "~1": `) {
		t.Fatalf("got %v, want invalid constraint error", err)
	}
}

func TestOrderInvalidConstraintShape(t *testing.T) {
	_, err := Order([]Module{
		mod("a", "0.1.0", nil),
		mod("b", "0.1.0", map[string]string{"a": ">=1.0"}),
	})
	if err == nil || !strings.Contains(err.Error(), `module "b" requires "a" with invalid constraint ">=1.0": `) {
		t.Fatalf("got %v, want invalid constraint error", err)
	}
}

func TestOrderRangeConstraint(t *testing.T) {
	_, err := Order([]Module{
		mod("a", "2.0.0", nil),
		mod("b", "0.1.0", map[string]string{"a": "^1.2"}),
	})
	want := `module "b" requires "a" ^1.2, but the build has 2.0.0`
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
}

// "admin-sdk" is checked against the build's admin SDK version, never looked up as a module.
func TestOrderAdminSDK(t *testing.T) {
	_, err := Order([]Module{mod("a", "0.1.0", map[string]string{"admin-sdk": "^0.2"})})
	if want := `module "a" requires "admin-sdk" ^0.2, but the build has 0.1.1`; err == nil || err.Error() != want {
		t.Fatalf("Order = %v, want %q", err, want)
	}
	if version.AdminSDK != "0.1.1" {
		t.Fatalf("version.AdminSDK = %q, the test above assumes 0.1.1", version.AdminSDK)
	}
	if _, err := Order([]Module{mod("a", "0.1.0", map[string]string{"admin-sdk": "^0.1"})}); err != nil {
		t.Fatalf("Order with admin-sdk ^0.1 = %v", err)
	}
}
