package adminapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
)

// RoleOut is a role with what it grants and how many assignments use it.
type RoleOut struct {
	ID          int64    `json:"id"`
	Key         string   `json:"key,omitempty" doc:"Set for the default roles only"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions" nullable:"false"`
	Users       int      `json:"users" doc:"Assignments (user x site) using the role"`
}

// PermissionOut is a registered permission.
type PermissionOut struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Group string `json:"group"`
}

type roleBody struct {
	Name        string   `json:"name" minLength:"1" maxLength:"100"`
	Permissions []string `json:"permissions" nullable:"false" maxItems:"1000"`
}

type roleOut struct{ Body RoleOut }
type rolesOut struct{ Body []RoleOut }
type permissionsOut struct{ Body []PermissionOut }

type createRoleIn struct{ Body roleBody }

type updateRoleIn struct {
	Role int64 `path:"role"`
	Body roleBody
}

type roleParam struct {
	Role int64 `path:"role"`
}

func toRoleOut(r auth.Role) RoleOut {
	perms := r.Permissions
	if perms == nil {
		perms = []string{}
	}
	return RoleOut{ID: r.ID, Key: r.Key, Name: r.Name, Permissions: perms, Users: r.Users}
}

// checkRoleBody validates a role's name and permission ids as domain errors (422).
func checkRoleBody(d Deps, b roleBody) (string, error) {
	name := strings.TrimSpace(b.Name)
	if name == "" {
		return "", problem(http.StatusUnprocessableEntity, "invalid_name", "name is required", fieldErr("/name", "name is required"))
	}
	known := map[string]bool{}
	for _, p := range d.perms() {
		known[p.ID] = true
	}
	var errs []error
	for i, id := range b.Permissions {
		if !known[id] {
			errs = append(errs, fieldErr("/permissions/"+strconv.Itoa(i), "unknown permission"))
		}
	}
	if len(errs) > 0 {
		return "", problem(http.StatusUnprocessableEntity, "unknown_permission", "unknown permission", errs...)
	}
	return name, nil
}

func roleWriteErr(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, auth.ErrNotFound):
		return problem(http.StatusNotFound, "not_found", "no such role")
	case errors.Is(err, auth.ErrRoleName):
		return problem(http.StatusConflict, "role_name_taken", "a role with this name already exists",
			fieldErr("/name", "already taken"))
	}
	return fail(ctx, "write role", err)
}

func registerRolesOps(api huma.API, d Deps) {
	Register(api, Access{AnySitePerm: "users.manage"}, huma.Operation{
		OperationID: "roles-list", Method: http.MethodGet, Path: "/roles", Tags: []string{"roles"},
		Summary: "Roles with their permissions and use",
	}, func(ctx context.Context, _ *struct{}) (*rolesOut, error) {
		roles, err := d.Auth.ListRoles(ctx)
		if err != nil {
			return nil, fail(ctx, "list roles", err)
		}
		out := &rolesOut{Body: make([]RoleOut, 0, len(roles))}
		for _, r := range roles {
			out.Body = append(out.Body, toRoleOut(r))
		}
		return out, nil
	})

	Register(api, Access{AnySitePerm: "users.manage"}, huma.Operation{
		OperationID: "permissions-list", Method: http.MethodGet, Path: "/permissions", Tags: []string{"roles"},
		Summary: "Registered permissions in registration order",
	}, func(ctx context.Context, _ *struct{}) (*permissionsOut, error) {
		out := &permissionsOut{Body: []PermissionOut{}}
		for _, p := range d.perms() {
			out.Body = append(out.Body, PermissionOut{ID: p.ID, Label: p.Label, Group: p.Group})
		}
		return out, nil
	})

	Register(api, Access{Owner: true}, huma.Operation{
		OperationID: "roles-create", Method: http.MethodPost, Path: "/roles", Tags: []string{"roles"},
		Summary: "Create a role", DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *createRoleIn) (*roleOut, error) {
		name, err := checkRoleBody(d, in.Body)
		if err != nil {
			return nil, err
		}
		r, err := d.Auth.CreateRole(ctx, name, in.Body.Permissions)
		if err != nil {
			return nil, roleWriteErr(ctx, err)
		}
		return &roleOut{Body: toRoleOut(r)}, nil
	})

	Register(api, Access{Owner: true}, huma.Operation{
		OperationID: "roles-update", Method: http.MethodPut, Path: "/roles/{role}", Tags: []string{"roles"},
		Summary: "Rename a role and replace its permissions",
	}, func(ctx context.Context, in *updateRoleIn) (*roleOut, error) {
		name, err := checkRoleBody(d, in.Body)
		if err != nil {
			return nil, err
		}
		r, err := d.Auth.UpdateRole(ctx, in.Role, name, in.Body.Permissions)
		if err != nil {
			return nil, roleWriteErr(ctx, err)
		}
		return &roleOut{Body: toRoleOut(r)}, nil
	})

	Register(api, Access{Owner: true}, huma.Operation{
		OperationID: "roles-delete", Method: http.MethodDelete, Path: "/roles/{role}", Tags: []string{"roles"},
		Summary: "Delete a role nobody uses", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *roleParam) (*struct{}, error) {
		err := d.Auth.DeleteRole(ctx, in.Role)
		switch {
		case errors.Is(err, auth.ErrNotFound):
			return nil, problem(http.StatusNotFound, "not_found", "no such role")
		case errors.Is(err, auth.ErrRoleInUse):
			return nil, problem(http.StatusConflict, "role_in_use", "the role is still assigned to someone")
		case err != nil:
			return nil, fail(ctx, "delete role", err)
		}
		return nil, nil
	})
}
