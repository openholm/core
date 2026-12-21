package adminapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/media"
)

// MediaGroup is a library folder or tag with how many files it holds (the trash left out).
type MediaGroup struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Files int    `json:"files"`
}

type groupsOut struct {
	Body []MediaGroup `nullable:"false"`
}

type groupOut struct{ Body MediaGroup }

type groupNameBody struct {
	Name string `json:"name" minLength:"1" maxLength:"64"`
}

type groupCreateIn struct {
	Site int64 `path:"site"`
	Body groupNameBody
}

type groupIn struct {
	Site int64 `path:"site"`
	ID   int64 `path:"id"`
}

type groupRenameIn struct {
	Site int64 `path:"site"`
	ID   int64 `path:"id"`
	Body groupNameBody
}

func groupOf(g media.Group) MediaGroup { return MediaGroup{ID: g.ID, Name: g.Name, Files: g.Files} }

// groupErr maps what a folder or tag change returns to an answer.
func groupErr(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, media.ErrNotFound):
		return problem(http.StatusNotFound, "not_found", "no such folder or tag")
	case errors.Is(err, media.ErrExists):
		return problem(http.StatusConflict, "exists", "that name is taken", fieldErr("/name", "that name is taken"))
	case errors.Is(err, media.ErrNotEmpty):
		return problem(http.StatusConflict, "not_empty", "files are still in it")
	case errors.Is(err, media.ErrEmptyName):
		return problem(http.StatusUnprocessableEntity, "invalid_name", "a name is needed", fieldErr("/name", "a name is needed"))
	}
	return fail(ctx, "media groups", err)
}

// groupStore is what the folder and tag operations call on the store for one kind of group.
type groupStore struct {
	list   func(ctx context.Context, siteID int64) ([]media.Group, error)
	rename func(ctx context.Context, siteID, id int64, name string) (media.Group, error)
	remove func(ctx context.Context, siteID, id int64) error
}

// registerFolderOps adds the library's folders and tags (flat folders, one per file; many tags; both made inline,
// renamed and removed when empty from the filter menu). Any role on the site lists them; changes need media.manage.
// Tags are made by naming them on a file; folders also here.
func registerFolderOps(api huma.API, d Deps) {
	read := Access{SiteMember: true}
	manage := Access{SitePerm: media.PermManage}
	tags := []string{"media"}

	Register(api, manage, huma.Operation{
		OperationID: "media-folder-create", Method: http.MethodPost, Path: "/sites/{site}/media/folders", Tags: tags,
		Summary: "Make a folder, or find the one with that name",
	}, func(ctx context.Context, in *groupCreateIn) (*groupOut, error) {
		s, _ := SiteFrom(ctx)
		g, err := d.Media.CreateFolder(ctx, s.ID, in.Body.Name)
		if err != nil {
			return nil, groupErr(ctx, err)
		}
		return &groupOut{groupOf(g)}, nil
	})

	for _, k := range []struct {
		one, many string
		gs        groupStore
	}{
		{"folder", "folders", groupStore{d.Media.Folders, d.Media.RenameFolder, d.Media.DeleteFolder}},
		{"tag", "tags", groupStore{d.Media.Tags, d.Media.RenameTag, d.Media.DeleteTag}},
	} {
		gs := k.gs
		Register(api, read, huma.Operation{
			OperationID: "media-" + k.many, Method: http.MethodGet, Path: "/sites/{site}/media/" + k.many, Tags: tags,
			Summary: "The library's " + k.many + " by name, with their files",
		}, func(ctx context.Context, _ *mediaSiteIn) (*groupsOut, error) {
			s, _ := SiteFrom(ctx)
			all, err := gs.list(ctx, s.ID)
			if err != nil {
				return nil, groupErr(ctx, err)
			}
			out := make([]MediaGroup, len(all))
			for i, g := range all {
				out[i] = groupOf(g)
			}
			return &groupsOut{out}, nil
		})

		Register(api, manage, huma.Operation{
			OperationID: "media-" + k.one + "-rename", Method: http.MethodPatch, Path: "/sites/{site}/media/" + k.many + "/{id}", Tags: tags,
			Summary: "Rename a " + k.one,
		}, func(ctx context.Context, in *groupRenameIn) (*groupOut, error) {
			s, _ := SiteFrom(ctx)
			g, err := gs.rename(ctx, s.ID, in.ID, in.Body.Name)
			if err != nil {
				return nil, groupErr(ctx, err)
			}
			return &groupOut{groupOf(g)}, nil
		})

		Register(api, manage, huma.Operation{
			OperationID: "media-" + k.one + "-delete", Method: http.MethodDelete, Path: "/sites/{site}/media/" + k.many + "/{id}", Tags: tags,
			Summary: "Remove an empty " + k.one, DefaultStatus: http.StatusNoContent,
		}, func(ctx context.Context, in *groupIn) (*struct{}, error) {
			s, _ := SiteFrom(ctx)
			if err := gs.remove(ctx, s.ID, in.ID); err != nil {
				return nil, groupErr(ctx, err)
			}
			return nil, nil
		})
	}
}
