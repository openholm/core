package adminapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/media/storage"
)

type mediaBulkIn struct {
	Site int64 `path:"site"`
	Body struct {
		Action string   `json:"action" enum:"tag,untag,move,delete,hide,restore,purge" doc:"What to do with each file"`
		PIDs   []string `json:"pids" minItems:"1" maxItems:"200"`
		Value  string   `json:"value,omitempty" maxLength:"255" doc:"tag, untag: the tag's name; move: the folder's id, empty for none; hide: false shows the files again"`
	}
}

// BulkResult is what a bulk action did to one file: ok, or a code (not_found, in_use with the uses, trashed,
// not_trashed, changed, lost, no_folder, storage_unavailable, failed).
type BulkResult struct {
	PID  string     `json:"pid"`
	OK   bool       `json:"ok"`
	Code string     `json:"code,omitempty"`
	Uses []MediaUse `json:"uses,omitempty" doc:"in_use: where the file is used"`
}

// BulkOut is the outcome of a bulk action, file by file ("2 of 3 are used in documents").
type BulkOut struct {
	Results []BulkResult `json:"results" nullable:"false"`
	Done    int          `json:"done"`
	Refused int          `json:"refused"`
}

type bulkOut struct{ Body BulkOut }

// registerBulkOps adds the library's bulk actions for media.manage. Each file is changed on its own:
// one refused never stops the others, but for a storage that does not answer: each file more would wait for it as long.
func registerBulkOps(api huma.API, d Deps) {
	Register(api, Access{SitePerm: media.PermManage}, huma.Operation{
		OperationID: "media-bulk", Method: http.MethodPost, Path: "/sites/{site}/media/bulk", Tags: []string{"media"},
		Summary: "Tag, untag, move, hide, delete, restore or purge many files",
		Description: "Delete trashes the unused files and reports the used ones (in_use). Restore takes files out of the trash; " +
			"purge deletes files in the trash forever, at once and without a way back.",
	}, func(ctx context.Context, in *mediaBulkIn) (*bulkOut, error) {
		s, _ := SiteFrom(ctx)
		u, _ := UserFrom(ctx)
		b := in.Body
		var p media.Patch
		switch b.Action {
		case "tag", "untag":
			if media.GroupName(b.Value) == "" {
				return nil, problem(http.StatusUnprocessableEntity, "invalid_value", "a tag name is needed", fieldErr("/value", "a tag name is needed"))
			}
			if b.Action == "tag" {
				p.AddTags = []string{b.Value}
			} else {
				p.RemoveTags = []string{b.Value}
			}
		case "move":
			var id int64
			if b.Value != "" {
				// Checked before any file moves: one bad folder must not leave half the files moved.
				id = parseID(b.Value)
				fs, err := d.Media.Folders(ctx, s.ID)
				if err != nil {
					return nil, fail(ctx, "media folders", err)
				}
				if !slices.ContainsFunc(fs, func(f media.Group) bool { return f.ID == id }) {
					return nil, problem(http.StatusUnprocessableEntity, "no_folder", "no such folder", fieldErr("/value", "no such folder"))
				}
			}
			p.Folder = &id
		case "hide":
			hide := b.Value != "false"
			p.Hidden = &hide
		}
		p.By = u.ID
		out := BulkOut{Results: make([]BulkResult, 0, len(b.PIDs))}
		seen := map[string]bool{}
		down := false
		for _, pid := range b.PIDs {
			if seen[pid] {
				continue
			}
			seen[pid] = true
			r := BulkResult{PID: pid, Code: storageUnavailable}
			if !down {
				r = d.bulkOne(ctx, s.ID, b.Action, pid, p)
				down = r.Code == storageUnavailable
			}
			if r.OK {
				out.Done++
			} else {
				out.Refused++
			}
			out.Results = append(out.Results, r)
		}
		return &bulkOut{out}, nil
	})
}

// bulkOne applies a bulk action to one file and announces its change; a refusal or a failure is its result's code.
func (d Deps) bulkOne(ctx context.Context, siteID int64, action, pid string, p media.Patch) BulkResult {
	r := BulkResult{PID: pid}
	var err error
	switch action {
	case "delete":
		var changed bool
		_, changed, err = d.Media.Trash(ctx, siteID, pid)
		if err == nil && changed {
			d.Events.Publish(ctx, events.Event{Name: events.MediaDeleted, SiteID: siteID, Media: pid})
		}
	case "restore":
		var changed bool
		_, changed, err = d.Media.Restore(ctx, siteID, pid)
		if err == nil && changed {
			d.Events.Publish(ctx, events.Event{Name: events.MediaUpdated, SiteID: siteID, Media: pid})
		}
	case "purge":
		// No event: the file left the sites when it was trashed.
		if err = d.Media.Purge(ctx, siteID, pid); err == nil {
			slog.InfoContext(ctx, "media: deleted forever", "pid", pid, "site", siteID, "by", p.By)
		}
	default:
		var changed bool
		if _, _, changed, err = d.Media.Update(ctx, siteID, pid, p); err == nil && changed {
			d.Events.Publish(ctx, events.Event{Name: events.MediaUpdated, SiteID: siteID, Media: pid})
		}
	}
	var inUse *media.InUseError
	switch {
	case err == nil:
		r.OK = true
	case errors.As(err, &inUse):
		r.Code, r.Uses = "in_use", d.useOuts(ctx, inUse.Uses)
	case errors.Is(err, media.ErrNotFound):
		r.Code = "not_found"
	case errors.Is(err, media.ErrTrashed):
		r.Code = "trashed"
	case errors.Is(err, media.ErrNotTrashed):
		r.Code = "not_trashed"
	case errors.Is(err, media.ErrChanged):
		r.Code = "changed"
	case errors.Is(err, storage.ErrNotFound):
		r.Code = "lost" // the original is missing: nothing to restore
	case errors.Is(err, media.ErrStorage):
		slog.ErrorContext(ctx, "adminapi: media bulk", "pid", pid, "action", action, "err", err)
		r.Code = storageUnavailable
	case errors.Is(err, media.ErrNoFolder):
		r.Code = "no_folder" // removed meanwhile
	default:
		// Logged; the files before and after keep their outcome.
		slog.ErrorContext(ctx, "adminapi: media bulk", "pid", pid, "action", action, "err", err)
		r.Code = "failed"
	}
	return r
}
