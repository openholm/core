package adminapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// PermModules lets a role switch the site's modules on and off.
const PermModules = "modules.manage"

// Kinds of registration for Deps.ModuleOf.
const (
	OwnedCollection = "collection" // id: the collection type
	OwnedMenu       = "menu"       // id: "<section>/<item id>"
	OwnedSettings   = "settings"   // id: the settings group
	OwnedGroup      = "group"      // id: the Content panel group (Registrar.PanelGroup)
)

// ownerKey is the Operation.Metadata key holding the module that registered an operation.
const ownerKey = "openholm.module"

// ModuleOps are the admin API operations of one module (Registrar.API).
type ModuleOps struct {
	Module   string
	Register func(api huma.API)
}

// ownedAPI hands a module's Register an API that records the module on every operation it adds, so the guard can
// answer 404 on a site where the module is off.
type ownedAPI struct {
	huma.API
	module string
}

func (o ownedAPI) Adapter() huma.Adapter { return ownedAdapter{o.API.Adapter(), o.module} }

type ownedAdapter struct {
	huma.Adapter
	module string
}

func (o ownedAdapter) Handle(op *huma.Operation, h func(huma.Context)) {
	if op.Metadata == nil {
		op.Metadata = map[string]any{}
	}
	op.Metadata[ownerKey] = o.module
	o.Adapter.Handle(op, h)
}

// ModuleLock says why a module cannot be switched off on a site.
type ModuleLock struct {
	Kind string `json:"kind" enum:"theme,module" doc:"theme: the site's theme needs it; module: another module on the site needs it"`
	Name string `json:"name" doc:"The theme's or the module's name"`
}

// ModuleOut is a module of the build as a site has it (Modules section).
type ModuleOut struct {
	Name        string      `json:"name"`
	Version     string      `json:"version"`
	Description string      `json:"description"`
	Enabled     bool        `json:"enabled" doc:"On for this site"`
	LockedBy    *ModuleLock `json:"lockedBy,omitempty" doc:"Set when it cannot be switched off; absent when it can"`
}

// ErrUnknownModule is Deps.SetModule's answer for a module not in the build.
var ErrUnknownModule = errors.New("no such module")

// LockedError is Deps.SetModule's refusal to switch off a module something on the site needs.
type LockedError struct{ By ModuleLock }

func (e *LockedError) Error() string { return "the module is needed by " + e.By.Kind + " " + e.By.Name }

// lockedInfo carries a lock into the problem answer.
type lockedInfo struct{ by ModuleLock }

func (lockedInfo) Error() string { return "locked" }

type modulesOut struct{ Body []ModuleOut }

type putModuleIn struct {
	Site int64  `path:"site"`
	Name string `path:"name"`
	Body struct {
		Enabled bool `json:"enabled"`
	}
}

type moduleOut struct{ Body ModuleOut }

// moduleOn says whether the module that made a registration is on for the site; the core's always are.
func (d Deps) moduleOn(ctx context.Context, siteID int64, kind, id string) (bool, error) {
	if d.ModuleOf == nil || d.ModuleOn == nil {
		return true, nil
	}
	m := d.ModuleOf(kind, id)
	if m == "" {
		return true, nil
	}
	return d.ModuleOn(ctx, siteID, m)
}

// moduleOff is the answer for a registration of a module that is off on the site.
func moduleOff() error {
	return problem(http.StatusNotFound, "module_off", "the module is off on this site")
}

func registerModulesOps(api huma.API, d Deps) {
	access := Access{SitePerm: PermModules, Token: TokenSettings}
	tags := []string{"modules"}

	list := func(ctx context.Context, siteID int64) ([]ModuleOut, error) {
		if d.Modules == nil {
			return []ModuleOut{}, nil
		}
		out, err := d.Modules(ctx, siteID)
		if out == nil {
			out = []ModuleOut{}
		}
		return out, err
	}

	Register(api, access, huma.Operation{
		OperationID: "modules-list", Method: http.MethodGet, Path: "/sites/{site}/modules", Tags: tags,
		Summary: "The modules of the build, whether each is on for the site and what keeps it on",
	}, func(ctx context.Context, _ *siteParam) (*modulesOut, error) {
		st, _ := SiteFrom(ctx)
		out, err := list(ctx, st.ID)
		if err != nil {
			return nil, fail(ctx, "modules", err)
		}
		return &modulesOut{Body: out}, nil
	})

	Register(api, access, huma.Operation{
		OperationID: "modules-put", Method: http.MethodPut, Path: "/sites/{site}/modules/{name}", Tags: tags,
		Summary: "Switch a module on or off for the site; its sections, routes and pages come and go at once, the data stays. " +
			"Switching one on also switches on the modules it needs",
	}, func(ctx context.Context, in *putModuleIn) (*moduleOut, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		if d.SetModule == nil {
			return nil, problem(http.StatusNotFound, "not_found", "no such module")
		}
		var locked *LockedError
		switch err := d.SetModule(ctx, st.ID, in.Name, in.Body.Enabled, u.ID); {
		case errors.Is(err, ErrUnknownModule):
			return nil, problem(http.StatusNotFound, "not_found", "no such module")
		case errors.As(err, &locked):
			return nil, problem(http.StatusConflict, "module_locked", locked.Error(), lockedInfo{locked.By})
		case err != nil:
			return nil, fail(ctx, "set module", err)
		}
		out, err := list(ctx, st.ID)
		if err != nil {
			return nil, fail(ctx, "modules", err)
		}
		for _, m := range out {
			if m.Name == in.Name {
				return &moduleOut{Body: m}, nil
			}
		}
		return nil, problem(http.StatusNotFound, "not_found", "no such module")
	})
}
