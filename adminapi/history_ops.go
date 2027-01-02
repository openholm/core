package adminapi

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/events"
	"openholm.com/core/module"
)

// RevisionOut is a stored copy of an entry: a published "version" or a "checkpoint" (a
// draft kept before it was replaced). History lists leave out fields and blocks.
type RevisionOut struct {
	ID                 int64           `json:"id" doc:"Send it as revision to restore, or to GET one revision"`
	Kind               string          `json:"kind" enum:"version,checkpoint"`
	N                  int             `json:"n" doc:"Version number from 1; 0 for a checkpoint"`
	Slug               string          `json:"slug"`
	Fields             json.RawMessage `json:"fields,omitempty" doc:"Any JSON; only in a single revision"`
	Blocks             json.RawMessage `json:"blocks,omitempty" doc:"Any JSON; only in a single revision"`
	CreatedAt          string          `json:"createdAt" doc:"UTC, 2006-01-02T15:04:05Z"`
	CreatedBy          *int64          `json:"createdBy"`
	CreatedByName      string          `json:"createdByName" doc:"Empty when the id is null or the account is gone"`
	CreatedByToken     *int64          `json:"createdByToken" doc:"Personal access token the write was made through; null for a signed-in user"`
	CreatedByTokenName string          `json:"createdByTokenName" doc:"Empty when the id is null; a revoked token keeps its name"`
	Note               string          `json:"note" doc:"Versions only"`
	RestoredFrom       int             `json:"restoredFrom" doc:"Version number this version was restored from; 0 when none"`
}

type revisionResp struct{ Body RevisionOut }
type historyResp struct{ Body []RevisionOut }

type revisionPath struct {
	Site int64  `path:"site"`
	Type string `path:"type"`
	ID   string `path:"id"`
	Rev  int64  `path:"rev"`
}

type restoreEntryIn struct {
	Site int64  `path:"site"`
	Type string `path:"type"`
	ID   string `path:"id"`
	Body struct {
		Revision int64  `json:"revision" doc:"Id of a version or checkpoint of this entry"`
		Version  string `json:"version" maxLength:"100"`
	}
}

type restoreBlockIn struct {
	Site int64  `path:"site"`
	Type string `path:"type"`
	ID   string `path:"id"`
	Body struct {
		Revision   int64  `json:"revision" doc:"Id of a version or checkpoint of this entry"`
		BlockID    string `json:"blockId,omitempty" maxLength:"100" doc:"Id of the block in that revision; required unless blockIndex is set"`
		BlockIndex *int   `json:"blockIndex,omitempty" minimum:"0" doc:"0-based position in that revision when the block has no id"`
		Version    string `json:"version" maxLength:"100"`
	}
}

// revisionBlockAt locates the block named by blockID (or blockIndex when blockID is empty) in raw blocks JSON.
func revisionBlockAt(raw json.RawMessage, blockID string, blockIndex int) (blockType string, ok bool) {
	var blocks []struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &blocks) != nil {
		return "", false
	}
	if blockID != "" {
		if blockIndex >= 0 && blockIndex < len(blocks) && blocks[blockIndex].ID == blockID {
			return blocks[blockIndex].Type, true
		}
		for _, b := range blocks {
			if b.ID == blockID {
				return b.Type, true
			}
		}
		return "", false
	}
	if blockIndex >= 0 && blockIndex < len(blocks) {
		return blocks[blockIndex].Type, true
	}
	return "", false
}

// revisions renders revisions with the names of the people behind them, in one query.
func (c collCall) revisions(rs ...module.Revision) ([]RevisionOut, error) {
	var ids []int64
	for _, r := range rs {
		if r.CreatedBy != nil {
			ids = append(ids, *r.CreatedBy)
		}
	}
	names, err := c.d.Auth.UserNames(c.ctx, ids)
	if err != nil {
		return nil, fail(c.ctx, "user names", err)
	}
	var tokenIDs []int64
	for _, r := range rs {
		if r.CreatedByToken != nil {
			tokenIDs = append(tokenIDs, *r.CreatedByToken)
		}
	}
	tokenNames, err := c.d.Auth.AccessTokenNames(c.ctx, tokenIDs)
	if err != nil {
		return nil, fail(c.ctx, "token names", err)
	}
	out := make([]RevisionOut, len(rs))
	for i, r := range rs {
		o := RevisionOut{
			ID: r.ID, Kind: r.Kind, N: r.N, Slug: r.Slug, Fields: r.Fields, Blocks: r.Blocks,
			CreatedAt: r.CreatedAt.UTC().Format(timeLayout), CreatedBy: r.CreatedBy, CreatedByToken: r.CreatedByToken,
			Note: r.Note, RestoredFrom: r.RestoredFrom,
		}
		if r.CreatedBy != nil {
			o.CreatedByName = names[*r.CreatedBy]
		}
		if r.CreatedByToken != nil {
			o.CreatedByTokenName = tokenNames[*r.CreatedByToken]
		}
		out[i] = o
	}
	return out, nil
}

// registerHistoryOps adds the history of an entry and the two ways back into its draft.
func registerHistoryOps(api huma.API, d Deps, base string) {
	read := Access{SiteMember: true, Token: TokenAllowed}
	publish := Access{SiteMember: true, Token: TokenPublish}
	tags := []string{"collections"}

	Register(api, read, huma.Operation{
		OperationID: "entries-history", Method: http.MethodGet, Path: base + "/{id}/history", Tags: tags,
		Summary: "Versions and checkpoints of an entry, newest first, without their content",
	}, func(ctx context.Context, in *entryPath) (*historyResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.needView(); err != nil {
			return nil, err
		}
		rs, err := c.def.Impl.History(ctx, c.site.ID, in.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		out, err := c.revisions(rs...)
		if err != nil {
			return nil, err
		}
		return &historyResp{Body: out}, nil
	})

	Register(api, read, huma.Operation{
		OperationID: "entries-revision", Method: http.MethodGet, Path: base + "/{id}/revisions/{rev}", Tags: tags,
		Summary: "One version or checkpoint with its fields and blocks",
	}, func(ctx context.Context, in *revisionPath) (*revisionResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.needView(); err != nil {
			return nil, err
		}
		r, err := c.def.Impl.Revision(ctx, c.site.ID, in.ID, in.Rev)
		if err != nil {
			return nil, c.entryErr(err)
		}
		out, err := c.revisions(r)
		if err != nil {
			return nil, err
		}
		return &revisionResp{Body: out[0]}, nil
	})

	Register(api, publish, huma.Operation{
		OperationID: "entries-discard", Method: http.MethodPost, Path: base + "/{id}/discard", Tags: tags,
		Summary: "Replace the draft with the live copy; the draft is kept as a checkpoint. 422 not_published when the entry is not live",
	}, func(ctx context.Context, in *entryStatusIn) (*entryResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.needView(); err != nil {
			return nil, err
		}
		cur, err := c.def.Impl.Get(ctx, c.site.ID, in.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		if err := c.needEdit(cur); err != nil {
			return nil, err
		}
		if err := c.needLocale(cur.Locale); err != nil {
			return nil, err
		}
		e, err := c.def.Impl.Discard(ctx, c.site.ID, in.ID, in.Body.Version, c.user.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		c.emit(events.ContentSaved, e)
		return c.one(e)
	})

	Register(api, publish, huma.Operation{
		OperationID: "entries-restore", Method: http.MethodPost, Path: base + "/{id}/restore", Tags: tags,
		Summary: "Replace the draft with a version or checkpoint; the draft is kept as a checkpoint and nothing goes live",
	}, func(ctx context.Context, in *restoreEntryIn) (*entryResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.needView(); err != nil {
			return nil, err
		}
		cur, err := c.def.Impl.Get(ctx, c.site.ID, in.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		if err := c.needEdit(cur); err != nil {
			return nil, err
		}
		if err := c.needLocale(cur.Locale); err != nil {
			return nil, err
		}
		r, err := c.def.Impl.Revision(ctx, c.site.ID, in.ID, in.Body.Revision)
		if err != nil {
			return nil, c.entryErr(err)
		}
		if c.fixed(cur.Slug) && r.Slug != cur.Slug {
			return nil, problem(http.StatusUnprocessableEntity, "fixed_slug", "this address cannot be changed",
				fieldErr("/slug", "this address cannot be changed"))
		}
		e, err := c.def.Impl.Restore(ctx, c.site.ID, in.ID, in.Body.Revision, in.Body.Version, c.user.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		c.emit(events.ContentSaved, e)
		return c.one(e)
	})

	Register(api, publish, huma.Operation{
		OperationID: "entries-restore-block", Method: http.MethodPost, Path: base + "/{id}/restore-block", Tags: tags,
		Summary: "Copy one block from a version or checkpoint into the draft; the other blocks, fields and slug stay as they are, and the replaced draft is kept as a checkpoint",
	}, func(ctx context.Context, in *restoreBlockIn) (*entryResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.needView(); err != nil {
			return nil, err
		}
		br, ok := c.def.Impl.(module.BlockRestorer)
		if !ok {
			return nil, problem(http.StatusUnprocessableEntity, "unsupported_block", "this collection does not support restoring a single block")
		}
		if in.Body.BlockID == "" && in.Body.BlockIndex == nil {
			return nil, problem(http.StatusUnprocessableEntity, "validation", "blockId or blockIndex is required",
				fieldErr("/blockId", "required"))
		}
		cur, err := c.def.Impl.Get(ctx, c.site.ID, in.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		if err := c.needEdit(cur); err != nil {
			return nil, err
		}
		if err := c.needLocale(cur.Locale); err != nil {
			return nil, err
		}
		r, err := c.def.Impl.Revision(ctx, c.site.ID, in.ID, in.Body.Revision)
		if err != nil {
			return nil, c.entryErr(err)
		}
		idx := -1
		if in.Body.BlockIndex != nil {
			idx = *in.Body.BlockIndex
		}
		typ, found := revisionBlockAt(r.Blocks, in.Body.BlockID, idx)
		if !found {
			return nil, problem(http.StatusNotFound, "not_found", "no such block in revision")
		}
		offered := c.d.siteCollection(c.def, c.d.testedThemes(c.site), nil).Blocks
		if _, supported := offered[typ]; !supported {
			return nil, problem(http.StatusUnprocessableEntity, "unsupported_block", "this block type is not supported by the current theme",
				fieldErr("/blockId", "this block type is not supported by the current theme"))
		}
		e, err := br.RestoreBlock(ctx, c.site.ID, in.ID, in.Body.Revision, in.Body.BlockID, idx, in.Body.Version, c.user.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		c.emit(events.ContentSaved, e)
		return c.one(e)
	})
}
