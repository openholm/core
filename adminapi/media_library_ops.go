package adminapi

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"

	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// MediaTextPatch changes a file's texts in one language; a text left out stays.
type MediaTextPatch struct {
	Alt     *string `json:"alt,omitempty" maxLength:"300" doc:"Default alt text: filled into the uses that have none"`
	Caption *string `json:"caption,omitempty" maxLength:"1000"`
	Credit  *string `json:"credit,omitempty" maxLength:"300"`
}

// tokenPatch reports whether a change of a file is one an API token may make: alt texts and the focal point only.
func tokenPatch(in *mediaPatchIn) bool {
	b := in.Body
	if b.Name != nil || b.Hidden != nil || b.Folder != nil || b.Tags != nil {
		return false
	}
	for _, t := range b.Text {
		if t.Caption != nil || t.Credit != nil {
			return false
		}
	}
	return true
}

type mediaPatchIn struct {
	Site int64  `path:"site"`
	PID  string `path:"pid"`
	Body struct {
		UpdatedAt string                    `json:"updatedAt" maxLength:"30" doc:"The file's updatedAt as loaded; another is 409 conflict"`
		Name      *string                   `json:"name,omitempty" maxLength:"255" doc:"Display name; the address follows it"`
		Focal     *MediaFocal               `json:"focal,omitempty"`
		Hidden    *bool                     `json:"hidden,omitempty" doc:"Hide from pickers; the file stays served"`
		Folder    *int64                    `json:"folder,omitempty" minimum:"0" doc:"A folder id; 0 takes the file out of its folder"`
		Tags      []string                  `json:"tags,omitempty" maxItems:"50" doc:"The file's tags by name, made on the fly; [] removes all"`
		Text      map[string]MediaTextPatch `json:"text,omitempty" doc:"Texts by locale"`
	}
}

// UnfilledUse is a use a new default alt did not reach: its page changed meanwhile, or the caller may not edit it.
type UnfilledUse struct {
	Type   string `json:"type"`
	Entry  string `json:"entry"`
	Locale string `json:"locale"`
	Title  string `json:"title"`
	Reason string `json:"reason" enum:"changed,forbidden,failed"`
}

// MediaPatched is a changed file with the uses its new default alt did not fill.
type MediaPatched struct {
	Item     MediaItem     `json:"item"`
	Unfilled []UnfilledUse `json:"unfilled" nullable:"false"`
}

type mediaPatchedOut struct{ Body MediaPatched }

// MediaStats are a site's library numbers.
type MediaStats struct {
	Files      int    `json:"files" doc:"Files in the library (the trash left out)"`
	Bytes      int64  `json:"bytes" doc:"Their size"`
	Unused     int    `json:"unused" doc:"Files nothing uses"`
	MissingAlt int    `json:"missingAlt" doc:"Files used somewhere without alt text"`
	Trashed    int    `json:"trashed,omitempty" doc:"Files in the trash"`
	Driver     string `json:"driver" enum:"local,s3" doc:"Where the originals are kept"`
}

type mediaStatsOut struct{ Body MediaStats }

type mediaSiteIn struct {
	Site int64 `path:"site"`
}

// MediaCrop is a fill preset a crop preview shows.
type MediaCrop struct {
	Name   string `json:"name"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// MediaPresets is what the file drawer needs of the site: where its files are served, its languages and the crops
// its theme makes.
type MediaPresets struct {
	Origin  string      `json:"origin" doc:"The site's public origin: a file's address is origin + its url"`
	Locales []string    `json:"locales" nullable:"false" doc:"The site's languages in order, the default first"`
	Fill    []MediaCrop `json:"fill" nullable:"false" doc:"Up to three fill presets of the site's theme: social first, then by name; the icons left out"`
}

type mediaPresetsOut struct{ Body MediaPresets }

// maxCrops is how many crop previews the drawer shows.
const maxCrops = 3

// fillCrops lists the fill presets worth a crop preview: social first, then the others by name; the core's other
// presets (icons) are left out.
func fillCrops(presets map[string]theme.Preset) []MediaCrop {
	out := []MediaCrop{}
	if p, ok := presets["social"]; ok && p.Op == "fill" {
		out = append(out, MediaCrop{Name: "social", Width: p.W, Height: p.H})
	}
	for _, name := range slices.Sorted(maps.Keys(presets)) {
		p := presets[name]
		if len(out) == maxCrops {
			break
		}
		if p.Op != "fill" || p.W <= 0 || p.H <= 0 || theme.IsBuiltinPreset(name) {
			continue
		}
		out = append(out, MediaCrop{Name: name, Width: p.W, Height: p.H})
	}
	return out
}

type mediaReplaceIn struct {
	Site    int64  `path:"site"`
	PID     string `path:"pid"`
	RawBody huma.MultipartFormFiles[posterForm]
}

type mediaDownloadIn struct {
	Site int64    `path:"site"`
	PIDs []string `query:"pids" required:"true" minItems:"1" maxItems:"200" doc:"The files, comma-separated pids"`
}

// usesInfo carries where a file is used into a 409 answer.
type usesInfo struct{ uses []MediaUse }

func (usesInfo) Error() string { return "in use" }

type mediaTrashIn struct {
	Site   int64  `path:"site"`
	Cursor string `query:"cursor" maxLength:"1000" doc:"The next value of the previous page"`
	Limit  int    `query:"limit" minimum:"0" maximum:"100" doc:"Files per page; 0 is 50"`
}

// libraryErr maps what a change of the library returns to an answer.
func libraryErr(ctx context.Context, what string, err error) error {
	switch {
	case errors.Is(err, media.ErrNotFound):
		return problem(http.StatusNotFound, "not_found", "no such file")
	case errors.Is(err, media.ErrTrashed):
		return problem(http.StatusConflict, "trashed", "the file is in the trash")
	case errors.Is(err, media.ErrChanged):
		return problem(http.StatusConflict, "conflict", "someone else changed this file")
	case errors.Is(err, media.ErrStorage):
		return storageDown(ctx, what, err)
	case errors.Is(err, media.ErrNoFolder):
		return problem(http.StatusUnprocessableEntity, "no_folder", "no such folder", fieldErr("/folder", "no such folder"))
	case errors.Is(err, media.ErrEmptyName):
		return problem(http.StatusUnprocessableEntity, "invalid_name", "a name is needed", fieldErr("/name", "a name is needed"))
	}
	return fail(ctx, what, err)
}

// registerLibraryOps adds the library: its numbers and downloads for any role on the site; every change of a file
// for media.manage.
func registerLibraryOps(api huma.API, d Deps) {
	read := Access{SiteMember: true}
	manage := Access{SitePerm: media.PermManage}
	tags := []string{"media"}

	Register(api, read, huma.Operation{
		OperationID: "media-stats", Method: http.MethodGet, Path: "/sites/{site}/media/stats", Tags: tags,
		Summary: "The library's numbers: files, bytes, unused, missing alt, storage driver",
	}, func(ctx context.Context, _ *mediaSiteIn) (*mediaStatsOut, error) {
		s, _ := SiteFrom(ctx)
		st, err := d.Media.Stats(ctx, s.ID)
		if err != nil {
			return nil, fail(ctx, "media stats", err)
		}
		return &mediaStatsOut{MediaStats{Files: st.Files, Bytes: st.Bytes, Unused: st.Unused, MissingAlt: st.MissingAlt, Trashed: st.Trashed, Driver: d.MediaDriver}}, nil
	})

	Register(api, Access{SiteMember: true, Token: TokenAllowed}, huma.Operation{
		OperationID: "media-presets", Method: http.MethodGet, Path: "/sites/{site}/media/presets", Tags: tags,
		Summary: "The file drawer's site facts: the public origin, the languages and the theme's fill presets",
	}, func(ctx context.Context, _ *mediaSiteIn) (*mediaPresetsOut, error) {
		s, _ := SiteFrom(ctx)
		presets := theme.BuiltinPresets()
		if d.Presets != nil {
			presets = d.Presets(s.Theme)
		}
		host := s.PrimaryHost
		if host == "" {
			host = s.Host
		}
		locales := make([]string, 0, len(s.Locales))
		for _, l := range s.Locales {
			locales = append(locales, l.Code)
		}
		return &mediaPresetsOut{MediaPresets{Origin: d.siteOrigin(host), Locales: locales, Fill: fillCrops(presets)}}, nil
	})

	Register(api, read, huma.Operation{
		OperationID: "media-download", Method: http.MethodGet, Path: "/sites/{site}/media/download", Tags: tags,
		Summary: "A zip of the files, under their names",
		Responses: map[string]*huma.Response{"200": {
			Description: "The zip",
			Content:     map[string]*huma.MediaType{"application/zip": {Schema: &huma.Schema{Type: "string", Format: "binary"}}},
		}},
	}, func(ctx context.Context, in *mediaDownloadIn) (*huma.StreamResponse, error) {
		items := make([]media.Item, 0, len(in.PIDs))
		seen := map[string]bool{}
		for _, pid := range in.PIDs {
			if seen[pid] {
				continue
			}
			seen[pid] = true
			it, err := d.siteFile(ctx, pid)
			if err != nil {
				return nil, err
			}
			items = append(items, it)
		}
		return &huma.StreamResponse{Body: func(hc huma.Context) {
			_, w := humachi.Unwrap(hc)
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", media.ContentDisposition("attachment", "media.zip"))
			if err := d.Media.WriteZip(ctx, w, items); err != nil {
				// The answer has started: the zip ends short.
				slog.ErrorContext(ctx, "adminapi: media zip", "err", err)
			}
		}}, nil
	})

	Register(api, Access{SitePerm: media.PermManage, Token: TokenAllowed}, huma.Operation{
		OperationID: "media-update", Method: http.MethodPatch, Path: "/sites/{site}/media/{pid}", Tags: tags,
		Summary: "Change a file: name, focal point, texts, folder, tags, hidden",
		Description: "updatedAt is the file's as loaded: another is 409 conflict. A new default alt is filled into the uses " +
			"that have none, in their drafts; the ones it could not reach are listed.",
	}, func(ctx context.Context, in *mediaPatchIn) (*mediaPatchedOut, error) {
		s, _ := SiteFrom(ctx)
		u, _ := UserFrom(ctx)
		b := in.Body
		if _, ok := TokenFrom(ctx); ok && !tokenPatch(in) {
			return nil, problem(http.StatusForbidden, "token_forbidden", "an API token may change only alt texts and the focal point")
		}
		at, err := time.Parse(timeLayout, b.UpdatedAt)
		if err != nil {
			return nil, problem(http.StatusUnprocessableEntity, "invalid_updated_at", "updatedAt is the file's as loaded",
				fieldErr("/updatedAt", "not a time of this API"))
		}
		p := media.Patch{UpdatedAt: at, By: u.ID, Name: b.Name, Hidden: b.Hidden, Folder: b.Folder, Tags: b.Tags,
			Text: make(map[string]media.TextPatch, len(b.Text))}
		if b.Focal != nil {
			p.Focal = &[2]float64{b.Focal.X, b.Focal.Y}
		}
		for loc, t := range b.Text {
			if !slices.ContainsFunc(s.Locales, func(l site.Locale) bool { return l.Code == loc }) {
				return nil, problem(http.StatusUnprocessableEntity, "invalid_locale", "not a language of the site",
					fieldErr("/text/"+loc, "not a language of the site"))
			}
			p.Text[loc] = media.TextPatch{Alt: t.Alt, Caption: t.Caption, Credit: t.Credit}
		}
		it, newAlts, changed, err := d.Media.Update(ctx, s.ID, in.PID, p)
		if err != nil {
			return nil, libraryErr(ctx, "media update", err)
		}
		if changed {
			d.Events.Publish(ctx, events.Event{Name: events.MediaUpdated, SiteID: s.ID, Media: it.PID})
		}
		unfilled := d.fillDefaultAlt(ctx, it, newAlts)
		out, err := d.mediaItem(ctx, it)
		if err != nil {
			return nil, fail(ctx, "media item", err)
		}
		return &mediaPatchedOut{MediaPatched{Item: out, Unfilled: unfilled}}, nil
	})

	Register(api, manage, huma.Operation{
		OperationID: "media-delete", Method: http.MethodDelete, Path: "/sites/{site}/media/{pid}", Tags: tags,
		Summary:       "Move a file nothing uses to the trash for 30 days; its address stops working at once",
		Description:   "409 in_use lists where the file is used: hide it from pickers instead.",
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *mediaFileIn) (*struct{}, error) {
		s, _ := SiteFrom(ctx)
		_, changed, err := d.Media.Trash(ctx, s.ID, in.PID)
		var inUse *media.InUseError
		if errors.As(err, &inUse) {
			return nil, problem(http.StatusConflict, "in_use", "the file is used", usesInfo{d.useOuts(ctx, inUse.Uses)})
		}
		if err != nil {
			return nil, libraryErr(ctx, "media delete", err)
		}
		if changed {
			d.Events.Publish(ctx, events.Event{Name: events.MediaDeleted, SiteID: s.ID, Media: in.PID})
		}
		return nil, nil
	})

	Register(api, manage, huma.Operation{
		OperationID: "media-trash", Method: http.MethodGet, Path: "/sites/{site}/media/trash", Tags: tags,
		Summary: "The files in the trash, the one trashed last first",
	}, func(ctx context.Context, in *mediaTrashIn) (*mediaPageOut, error) {
		s, _ := SiteFrom(ctx)
		return d.mediaPage(ctx, media.ListQuery{SiteID: s.ID, Trashed: true, After: in.Cursor, Limit: in.Limit})
	})

	Register(api, manage, huma.Operation{
		OperationID: "media-restore", Method: http.MethodPost, Path: "/sites/{site}/media/{pid}/restore", Tags: tags,
		Summary: "Take a file out of the trash (Undo)",
	}, func(ctx context.Context, in *mediaFileIn) (*mediaItemOut, error) {
		s, _ := SiteFrom(ctx)
		it, changed, err := d.Media.Restore(ctx, s.ID, in.PID)
		if err != nil {
			return nil, libraryErr(ctx, "media restore", err)
		}
		if changed {
			d.Events.Publish(ctx, events.Event{Name: events.MediaUpdated, SiteID: s.ID, Media: it.PID})
		}
		return d.itemOut(ctx, it)
	})

	Register(api, manage, huma.Operation{
		OperationID: "media-replace", Method: http.MethodPut, Path: "/sites/{site}/media/{pid}/file", Tags: tags,
		Summary: "Replace a file's bytes, keeping its id",
		Description: "Same kind only (an image may change format: JPG, PNG, WebP). The name follows the new file; the old " +
			"address redirects. The old bytes are deleted, the variants rebuilt and the pages showing the file rendered again. No Undo.",
		MaxBodyBytes: 33 << 20,
	}, func(ctx context.Context, in *mediaReplaceIn) (*mediaItemOut, error) {
		form := in.RawBody.Data()
		if form.File.File != nil {
			defer form.File.Close()
		}
		s, _ := SiteFrom(ctx)
		u, _ := UserFrom(ctx)
		it, err := d.Media.Replace(ctx, s.ID, in.PID, media.UploadInput{SiteID: s.ID, Name: form.File.Filename, Body: form.File, By: u.ID})
		switch {
		case errors.Is(err, media.ErrKindMismatch):
			return nil, problem(http.StatusUnprocessableEntity, "kind_mismatch", "Replace it with a file of the same kind")
		case errors.Is(err, media.ErrTrashed), errors.Is(err, media.ErrChanged):
			return nil, libraryErr(ctx, "media replace", err)
		case err != nil:
			return nil, d.uploadErr(ctx, err)
		}
		d.Events.Publish(ctx, events.Event{Name: events.MediaReplaced, SiteID: s.ID, Media: it.PID})
		return d.itemOut(ctx, it)
	})

	registerBulkOps(api, d)
	registerFolderOps(api, d)
	registerUsesOps(api, d)
}

// parseID reads a positive id; 0 when it is not one.
func parseID(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}
