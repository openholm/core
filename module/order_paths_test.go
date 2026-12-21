package module_test

import (
	"testing"

	"openholm.com/core/module"
	"openholm.com/core/module/internal/modtest"
)

// local is a module from this package; modtest.Stub comes from another one.
type local struct{}

func (*local) Info() module.Info               { return module.Info{Name: "x", Version: "0.1.0"} }
func (*local) Register(module.Registrar) error { return nil }

func TestOrderDuplicateNamesPaths(t *testing.T) {
	_, err := module.Order([]module.Module{
		&modtest.Stub{I: module.Info{Name: "x", Version: "0.1.0"}},
		&local{},
	})
	want := `duplicate module "x": openholm.com/core/module/internal/modtest and openholm.com/core/module_test`
	if err == nil || err.Error() != want {
		t.Fatalf("got %v, want %q", err, want)
	}
}
