package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/views"
)

// ViewOut is one of the person's saved views of a content list.
type ViewOut struct {
	ID        int64           `json:"id"`
	Type      string          `json:"type" doc:"The content type of the list"`
	Name      string          `json:"name"`
	Params    json.RawMessage `json:"params" doc:"A JSON object the admin reads: search, filters, sort, Table/Cards"`
	CreatedAt string          `json:"createdAt" doc:"UTC, 2006-01-02T15:04:05Z"`
	UpdatedAt string          `json:"updatedAt" doc:"UTC, 2006-01-02T15:04:05Z"`
}

func viewOut(v views.View) ViewOut {
	return ViewOut{ID: v.ID, Type: v.Type, Name: v.Name, Params: v.Params,
		CreatedAt: v.CreatedAt.UTC().Format(views.TimeLayout), UpdatedAt: v.UpdatedAt.UTC().Format(views.TimeLayout)}
}

type listViewsIn struct {
	Site int64  `path:"site"`
	Type string `query:"type" required:"true" doc:"The content type"`
}

type createViewIn struct {
	Site int64 `path:"site"`
	Body struct {
		Type   string          `json:"type"`
		Name   string          `json:"name" maxLength:"200"`
		Params json.RawMessage `json:"params" doc:"A JSON object of at most 4096 bytes"`
	}
}

type updateViewIn struct {
	Site int64 `path:"site"`
	ID   int64 `path:"id"`
	Body struct {
		Name   *string         `json:"name,omitempty" maxLength:"200"`
		Params json.RawMessage `json:"params,omitempty" doc:"A JSON object of at most 4096 bytes; left out: kept"`
	}
}

type viewPath struct {
	Site int64 `path:"site"`
	ID   int64 `path:"id"`
}

type viewResp struct{ Body ViewOut }
type viewsResp struct{ Body []ViewOut }

// viewErr answers a store error.
func viewErr(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, views.ErrNotFound):
		return problem(http.StatusNotFound, "not_found", "no such saved view")
	case errors.Is(err, views.ErrNameTaken):
		return problem(http.StatusConflict, "name_taken", "you already have a view with this name")
	case errors.Is(err, views.ErrInvalid):
		return problem(http.StatusUnprocessableEntity, "invalid_view", err.Error())
	}
	return fail(ctx, "saved views", err)
}

// needViewType refuses a type that is not a collection of the site, or one the person may not see.
func needViewType(ctx context.Context, d Deps, typ string) error {
	c, err := newCollCall(ctx, d, typ)
	if err != nil {
		return err
	}
	return c.needView()
}

// registerViewsOps serves the person's own saved views of the content lists; browser sessions only.
func registerViewsOps(api huma.API, d Deps) {
	acc := Access{SiteMember: true}
	tags := []string{"views"}
	const base = "/sites/{site}/views"

	Register(api, acc, huma.Operation{
		OperationID: "views-list", Method: http.MethodGet, Path: base, Tags: tags,
		Summary: "Your saved views of a content type's list, by name",
	}, func(ctx context.Context, in *listViewsIn) (*viewsResp, error) {
		if err := needViewType(ctx, d, in.Type); err != nil {
			return nil, err
		}
		u, _ := UserFrom(ctx)
		vs, err := d.Views.List(ctx, in.Site, u.ID, in.Type)
		if err != nil {
			return nil, viewErr(ctx, err)
		}
		out := make([]ViewOut, 0, len(vs))
		for _, v := range vs {
			out = append(out, viewOut(v))
		}
		return &viewsResp{Body: out}, nil
	})

	Register(api, acc, huma.Operation{
		OperationID: "views-create", Method: http.MethodPost, Path: base, Tags: tags,
		Summary: "Save a view of a content type's list", DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *createViewIn) (*viewResp, error) {
		if err := needViewType(ctx, d, in.Body.Type); err != nil {
			return nil, err
		}
		u, _ := UserFrom(ctx)
		v, err := d.Views.Create(ctx, views.View{SiteID: in.Site, UserID: u.ID, Type: in.Body.Type, Name: in.Body.Name, Params: in.Body.Params})
		if err != nil {
			return nil, viewErr(ctx, err)
		}
		return &viewResp{Body: viewOut(v)}, nil
	})

	Register(api, acc, huma.Operation{
		OperationID: "views-update", Method: http.MethodPut, Path: base + "/{id}", Tags: tags,
		Summary: "Rename a saved view or replace what it holds",
	}, func(ctx context.Context, in *updateViewIn) (*viewResp, error) {
		u, _ := UserFrom(ctx)
		v, err := d.Views.Update(ctx, in.Site, u.ID, in.ID, in.Body.Name, in.Body.Params)
		if err != nil {
			return nil, viewErr(ctx, err)
		}
		return &viewResp{Body: viewOut(v)}, nil
	})

	Register(api, acc, huma.Operation{
		OperationID: "views-delete", Method: http.MethodDelete, Path: base + "/{id}", Tags: tags,
		Summary: "Delete a saved view", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *viewPath) (*struct{}, error) {
		u, _ := UserFrom(ctx)
		if err := d.Views.Delete(ctx, in.Site, u.ID, in.ID); err != nil {
			return nil, viewErr(ctx, err)
		}
		return nil, nil
	})
}
