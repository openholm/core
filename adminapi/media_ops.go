package adminapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"

	"openholm.com/core/events"
	"openholm.com/core/media"
)

type mediaFileIn struct {
	Site int64  `path:"site"`
	PID  string `path:"pid" doc:"The file's public id, 12 lowercase hex characters"`
}

// fileResponses documents an operation answering with the file's bytes.
func fileResponses() map[string]*huma.Response {
	return map[string]*huma.Response{"200": {
		Description: "The file, with its type, ETag and Range support",
		Content:     map[string]*huma.MediaType{"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}}},
	}}
}

// registerMediaOps adds the admin's reads of a site's files: the admin never loads /_media on the sites' hosts. Any
// role on the site may read; trashed files are included.
func registerMediaOps(api huma.API, d Deps) {
	acc := Access{SiteMember: true}
	tags := []string{"media"}
	// serve streams the site's file pid through write. The admin revalidates instead of refetching:
	// private, no-cache, with the ETag the file is served with.
	serve := func(ctx context.Context, in *mediaFileIn, write func(w http.ResponseWriter, r *http.Request, it media.Item, h http.Header)) (*huma.StreamResponse, error) {
		s, _ := SiteFrom(ctx)
		it, err := d.Media.Get(ctx, s.ID, in.PID)
		if errors.Is(err, media.ErrNotFound) {
			return nil, problem(http.StatusNotFound, "not_found", "no such file")
		}
		if err != nil {
			return nil, fail(ctx, "media get", err)
		}
		return &huma.StreamResponse{Body: func(hc huma.Context) {
			r, w := humachi.Unwrap(hc)
			write(w, r, it, http.Header{"Cache-Control": {"private, no-cache"}})
		}}, nil
	}

	Register(api, acc, huma.Operation{
		OperationID: "media-raw", Method: http.MethodGet, Path: "/sites/{site}/media/{pid}/raw", Tags: tags,
		Summary:   "The original file, shown inline under its display name",
		Responses: fileResponses(),
	}, func(ctx context.Context, in *mediaFileIn) (*huma.StreamResponse, error) {
		return serve(ctx, in, func(w http.ResponseWriter, r *http.Request, it media.Item, h http.Header) {
			h.Set("Content-Disposition", media.ContentDisposition("inline", it.Name))
			d.Media.Serve(w, r, it, h)
		})
	})

	Register(api, acc, huma.Operation{
		OperationID: "media-thumb", Method: http.MethodGet, Path: "/sites/{site}/media/{pid}/thumb", Tags: tags,
		Summary:     "A small preview of the file for the library and pickers",
		Description: "An image's admin-thumb variant (fit 480x webp q75), built on first request; any other file as it is.",
		Responses:   fileResponses(),
	}, func(ctx context.Context, in *mediaFileIn) (*huma.StreamResponse, error) {
		return serve(ctx, in, d.Media.ServeThumb)
	})

	registerListOps(api, d)
	registerUploadOps(api, d)
	registerFromURL(api, d)
	registerLibraryOps(api, d)
}

type mediaListIn struct {
	Site       int64    `path:"site"`
	Q          string   `query:"q" maxLength:"200" doc:"Words in the file name or an alt text of any language"`
	Kind       []string `query:"kind" doc:"Kinds to keep, comma-separated: image, gif, svg, pdf, video" enum:"image,gif,svg,pdf,video"`
	Unused     bool     `query:"unused" doc:"Only files nothing uses"`
	MissingAlt bool     `query:"missingAlt" doc:"Only files used somewhere without alt text"`
	Recent     bool     `query:"recent" doc:"Only files the caller uploaded in the last 7 days"`
	Library    bool     `query:"library" doc:"Hidden files too (the library); pickers leave them out"`
	From       string   `query:"from" doc:"Uploaded on or after this day, YYYY-MM-DD (UTC)"`
	To         string   `query:"to" doc:"Uploaded on or before this day, YYYY-MM-DD (UTC)"`
	By         int64    `query:"by" doc:"Uploaded by this person (user id)"`
	Folder     string   `query:"folder" doc:"A folder id, or none for files in no folder"`
	Tag        int64    `query:"tag" doc:"A tag id"`
	Sort       string   `query:"sort" enum:"newest,oldest,name,size" doc:"Order: newest (default), oldest, name (A to Z), size (largest first)"`
	Cursor     string   `query:"cursor" maxLength:"1000" doc:"The next value of the previous page"`
	Limit      int      `query:"limit" minimum:"0" maximum:"100" doc:"Files per page; 0 is 50"`
}

// MediaPage is one page of a file list.
type MediaPage struct {
	Items []MediaItem `json:"items" nullable:"false"`
	Next  string      `json:"next" doc:"Cursor of the next page; empty on the last"`
}

type mediaPageOut struct{ Body MediaPage }

// recentDays is how far back the picker's Recent tab looks.
const recentDays = 7

// day parses a YYYY-MM-DD query value; "" is the zero time.
func day(v, name string) (time.Time, error) {
	if v == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.DateOnly, v)
	if err != nil {
		return time.Time{}, problem(http.StatusUnprocessableEntity, "invalid_date", "not a day (YYYY-MM-DD)", fieldErr(name, "not a day (YYYY-MM-DD)"))
	}
	return t, nil
}

// listQuery turns the list's query string into the store's query.
func (d Deps) listQuery(ctx context.Context, in *mediaListIn) (media.ListQuery, error) {
	s, _ := SiteFrom(ctx)
	u, _ := UserFrom(ctx)
	q := media.ListQuery{SiteID: s.ID, Library: in.Library, Q: in.Q, Kinds: in.Kind, Unused: in.Unused, MissingAlt: in.MissingAlt,
		By: in.By, Tag: in.Tag, Sort: in.Sort, After: in.Cursor, Limit: in.Limit}
	var err error
	if q.From, err = day(in.From, "from"); err != nil {
		return q, err
	}
	if q.To, err = day(in.To, "to"); err != nil {
		return q, err
	}
	if !q.To.IsZero() {
		q.To = q.To.AddDate(0, 0, 1) // the whole day
	}
	if in.Recent {
		q.By, q.From = u.ID, d.Now().AddDate(0, 0, -recentDays)
	}
	switch in.Folder {
	case "":
	case "none":
		q.NoFolder = true
	default:
		if q.Folder, err = strconv.ParseInt(in.Folder, 10, 64); err != nil || q.Folder <= 0 {
			return q, problem(http.StatusUnprocessableEntity, "invalid_folder", "not a folder id", fieldErr("folder", "not a folder id"))
		}
	}
	return q, nil
}

// registerListOps adds the reads of the library the pickers, media fields and the library screen use. Any role on
// the site may read.
func registerListOps(api huma.API, d Deps) {
	acc := Access{SiteMember: true, Token: TokenAllowed}
	tags := []string{"media"}

	Register(api, acc, huma.Operation{
		OperationID: "media-list", Method: http.MethodGet, Path: "/sites/{site}/media", Tags: tags,
		Summary:     "The site's files for a picker or the library, newest first by default",
		Description: "Trashed files are left out; hidden ones too unless library is set.",
	}, func(ctx context.Context, in *mediaListIn) (*mediaPageOut, error) {
		q, err := d.listQuery(ctx, in)
		if err != nil {
			return nil, err
		}
		return d.mediaPage(ctx, q)
	})

	Register(api, acc, huma.Operation{
		OperationID: "media-get", Method: http.MethodGet, Path: "/sites/{site}/media/{pid}", Tags: tags,
		Summary: "One file of the site, hidden or trashed included",
	}, func(ctx context.Context, in *mediaFileIn) (*mediaItemOut, error) {
		it, err := d.siteFile(ctx, in.PID)
		if err != nil {
			return nil, err
		}
		return d.itemOut(ctx, it)
	})
}

// mediaPage answers with the page of files q picks.
func (d Deps) mediaPage(ctx context.Context, q media.ListQuery) (*mediaPageOut, error) {
	items, more, err := d.Media.List(ctx, q)
	if errors.Is(err, media.ErrCursor) {
		return nil, problem(http.StatusUnprocessableEntity, "invalid_cursor", "not a cursor of this list")
	}
	if err != nil {
		return nil, fail(ctx, "media list", err)
	}
	out, err := d.mediaItems(ctx, items)
	if err != nil {
		return nil, fail(ctx, "media list", err)
	}
	page := MediaPage{Items: out}
	if more {
		page.Next = items[len(items)-1].Cursor()
	}
	return &mediaPageOut{page}, nil
}

// siteFile reads the call's site's file pid: 404 when the site has none.
func (d Deps) siteFile(ctx context.Context, pid string) (media.Item, error) {
	s, _ := SiteFrom(ctx)
	it, err := d.Media.Get(ctx, s.ID, pid)
	if errors.Is(err, media.ErrNotFound) {
		return media.Item{}, problem(http.StatusNotFound, "not_found", "no such file")
	}
	if err != nil {
		return media.Item{}, fail(ctx, "media get", err)
	}
	return it, nil
}

// itemOut answers with it.
func (d Deps) itemOut(ctx context.Context, it media.Item) (*mediaItemOut, error) {
	out, err := d.mediaItem(ctx, it)
	if err != nil {
		return nil, fail(ctx, "media item", err)
	}
	return &mediaItemOut{out}, nil
}

// MediaFocal is a file's focal point, x and y in 0…1.
type MediaFocal struct {
	X float64 `json:"x" minimum:"0" maximum:"1"`
	Y float64 `json:"y" minimum:"0" maximum:"1"`
}

// MediaText is a file's alt text, caption and credit in one language.
type MediaText struct {
	Alt     string `json:"alt"`
	Caption string `json:"caption"`
	Credit  string `json:"credit"`
}

// MediaItem is a file as the API answers it.
type MediaItem struct {
	PID           string               `json:"pid" doc:"Public id, 12 lowercase hex characters"`
	Kind          string               `json:"kind" enum:"image,gif,svg,pdf,video"`
	MIME          string               `json:"mime" doc:"Detected from the content, e.g. image/png"`
	Name          string               `json:"name" doc:"Display name, as uploaded"`
	URL           string               `json:"url" doc:"The file's path on the site's hosts: /_media/<pid>/<safe name>"`
	Size          int64                `json:"size" doc:"Bytes"`
	Width         int                  `json:"width" doc:"Pixels; 0 when unknown (PDF, video)"`
	Height        int                  `json:"height" doc:"Pixels; 0 when unknown (PDF, video)"`
	Pages         int                  `json:"pages" doc:"PDF page count; 0 when unknown or not a PDF"`
	Color         string               `json:"color" doc:"Dominant colour #rrggbb; empty when none"`
	Focal         MediaFocal           `json:"focal"`
	Poster        string               `json:"poster,omitempty" doc:"A video's poster image pid"`
	PosterVersion string               `json:"posterVersion,omitempty" doc:"The poster image's version, as version"`
	Hidden        bool                 `json:"hidden" doc:"Left out of pickers, still served"`
	Trashed       bool                 `json:"trashed"`
	TrashedAt     string               `json:"trashedAt,omitempty" doc:"In the trash: when it was moved there, UTC"`
	PurgeAt       string               `json:"purgeAt,omitempty" doc:"In the trash: when it is deleted forever, by the next daily purge after it, UTC"`
	Text          map[string]MediaText `json:"text" doc:"Default alt text, caption and credit by locale"`
	Uses          int                  `json:"uses" doc:"How many places use the file, a video it is the poster of included"`
	MissingAlt    []string             `json:"missingAlt" nullable:"false" doc:"Locales the file is used in without alt text"`
	Folder        int64                `json:"folder" doc:"The folder's id; 0 for none"`
	Tags          []string             `json:"tags" nullable:"false" doc:"Tag names, A to Z"`
	CreatedBy     int64                `json:"createdBy" doc:"The uploader's user id; 0 when unknown"`
	CreatedByName string               `json:"createdByName" doc:"The uploader's name; empty when unknown"`
	CreatedAt     string               `json:"createdAt" doc:"UTC, 2006-01-02T15:04:05Z"`
	UpdatedAt     string               `json:"updatedAt" doc:"UTC, 2006-01-02T15:04:05Z; send it back with a change"`
	Version       string               `json:"version" doc:"First 8 hex characters of the content's sha256; only a new file (Replace) changes it. Pictures of the file are asked for with it (?v=), so a change of texts or tags does not reload them"`
}

// mediaItem builds the answer for it with its details.
func (d Deps) mediaItem(ctx context.Context, it media.Item) (MediaItem, error) {
	out, err := d.mediaItems(ctx, []media.Item{it})
	if err != nil {
		return MediaItem{}, err
	}
	return out[0], nil
}

// mediaItems builds the answers for items, their details and uploaders read in a fixed number of queries.
func (d Deps) mediaItems(ctx context.Context, items []media.Item) ([]MediaItem, error) {
	out := make([]MediaItem, 0, len(items))
	if len(items) == 0 {
		return out, nil
	}
	dets, err := d.Media.DetailsOf(ctx, items)
	if err != nil {
		return nil, err
	}
	var by []int64
	for _, it := range items {
		if it.CreatedBy != 0 {
			by = append(by, it.CreatedBy)
		}
	}
	names, err := d.Auth.UserNames(ctx, by)
	if err != nil {
		return nil, err
	}
	s, _ := SiteFrom(ctx)
	for _, it := range items {
		det := dets[it.ID]
		text := make(map[string]MediaText, len(det.Text))
		for loc, t := range det.Text {
			text[loc] = MediaText{Alt: t.Alt, Caption: t.Caption, Credit: t.Credit}
		}
		var trashedAt, purgeAt string
		if it.Trashed() {
			trashedAt = it.TrashedAt.UTC().Format(timeLayout)
			purgeAt = it.TrashedAt.UTC().AddDate(0, 0, media.TrashDays).Format(timeLayout)
		}
		out = append(out, MediaItem{
			PID: it.PID, Kind: it.Kind, MIME: it.MIME, Name: it.Name, URL: it.Path(), Size: it.Size,
			Width: it.Width, Height: it.Height, Pages: it.Pages, Color: it.Color, Focal: MediaFocal{it.FocalX, it.FocalY},
			Poster: det.PosterPID, PosterVersion: det.PosterVersion, Version: it.Version(), Hidden: it.Hidden, Trashed: it.Trashed(),
			TrashedAt: trashedAt, PurgeAt: purgeAt, Text: text, Uses: det.Uses,
			MissingAlt: missingLocales(det.MissingAlt, s.DefaultLocale), Folder: it.FolderID, Tags: det.Tags,
			CreatedBy: it.CreatedBy, CreatedByName: names[it.CreatedBy],
			CreatedAt: it.CreatedAt.UTC().Format(timeLayout), UpdatedAt: it.UpdatedAt.UTC().Format(timeLayout),
		})
	}
	return out, nil
}

// missingLocales names a settings use's missing alt (no locale) by the site's default language; sorted, once each.
func missingLocales(locs []string, def string) []string {
	out := make([]string, 0, len(locs))
	for _, l := range locs {
		if l == "" {
			l = def
		}
		if !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	slices.Sort(out)
	return out
}

// duplicateInfo carries the file already in the library into a 409 answer.
type duplicateInfo struct{ item *MediaItem }

func (duplicateInfo) Error() string { return "duplicate" }

// uploadForm is the multipart body of an upload.
type uploadForm struct {
	File huma.FormFile `form:"file" required:"true" doc:"The file: JPG, PNG, WebP, GIF, SVG, PDF or MP4, at most 32 MB"`
	Copy bool          `form:"copy" required:"false" doc:"Keep the file even when the library has the same bytes (Upload copy)"`
}

type mediaUploadIn struct {
	Site    int64 `path:"site"`
	RawBody huma.MultipartFormFiles[uploadForm]
}

type posterForm struct {
	File huma.FormFile `form:"file" required:"true" doc:"The poster frame: JPG, PNG or WebP"`
}

type mediaPosterIn struct {
	Site    int64  `path:"site"`
	PID     string `path:"pid" doc:"The video's public id"`
	RawBody huma.MultipartFormFiles[posterForm]
}

type mediaItemOut struct {
	Body MediaItem
}

// storageUnavailable is the code of a media storage that failed (media.ErrStorage).
const storageUnavailable = "storage_unavailable"

// storageDown is the answer when the media storage failed; the reason is logged.
func storageDown(ctx context.Context, what string, err error) error {
	slog.ErrorContext(ctx, "adminapi: "+what, "err", err)
	return problem(http.StatusServiceUnavailable, storageUnavailable, "The media storage does not answer. Nothing was changed; try again.")
}

// uploadErr maps what an upload returns to an answer.
func (d Deps) uploadErr(ctx context.Context, err error) error {
	var dup *media.DuplicateError
	switch {
	case errors.As(err, &dup):
		existing, derr := d.mediaItem(ctx, dup.Existing)
		if derr != nil {
			return fail(ctx, "media duplicate", derr)
		}
		return problem(http.StatusConflict, "duplicate", "Already in the library", duplicateInfo{&existing})
	case errors.Is(err, media.ErrTooLarge):
		return problem(http.StatusRequestEntityTooLarge, "too_large", "Files can be at most 32 MB")
	case errors.Is(err, media.ErrTurnTooLarge):
		return problem(http.StatusUnprocessableEntity, "turn_too_large",
			"A WebP image that needs turning upright can be at most 3 megapixels")
	case errors.Is(err, media.ErrTooManyPixels):
		return problem(http.StatusUnprocessableEntity, "too_many_pixels", "Images can be at most 25 megapixels")
	case errors.Is(err, media.ErrUnsupported):
		return problem(http.StatusUnprocessableEntity, "unsupported", "Use JPG, PNG, WebP, GIF, SVG, PDF and MP4")
	case errors.Is(err, media.ErrNotFound):
		return problem(http.StatusNotFound, "not_found", "no such file")
	case errors.Is(err, media.ErrStorage):
		return storageDown(ctx, "media upload", err)
	case errors.Is(err, media.ErrNotVideo):
		return problem(http.StatusUnprocessableEntity, "not_video", "Only a video has a poster frame")
	}
	return fail(ctx, "media upload", err)
}

// registerUploadOps adds uploads: anyone with media.upload on the site.
func registerUploadOps(api huma.API, d Deps) {
	acc := Access{SitePerm: media.PermUpload}
	upload := Access{SitePerm: media.PermUpload, Token: TokenAllowed}
	tags := []string{"media"}
	// The form's file is closed here; dropForms removes its temp file.
	done := func(f huma.FormFile) {
		if f.File != nil {
			f.Close()
		}
	}

	Register(api, upload, huma.Operation{
		OperationID: "media-upload", Method: http.MethodPost, Path: "/sites/{site}/media", Tags: tags,
		Summary: "Upload a file to the site's library", DefaultStatus: http.StatusCreated,
		Description:  "The type comes from the content. 409 duplicate names the file with the same bytes; send copy=1 to keep both.",
		MaxBodyBytes: 33 << 20,
	}, func(ctx context.Context, in *mediaUploadIn) (*mediaItemOut, error) {
		form := in.RawBody.Data()
		defer done(form.File)
		s, _ := SiteFrom(ctx)
		u, _ := UserFrom(ctx)
		it, err := d.Media.Upload(ctx, media.UploadInput{SiteID: s.ID, Name: form.File.Filename, Body: form.File, By: u.ID, Copy: form.Copy})
		if err != nil {
			return nil, d.uploadErr(ctx, err)
		}
		d.Events.Publish(ctx, events.Event{Name: events.MediaUploaded, SiteID: s.ID, Media: it.PID})
		out, err := d.mediaItem(ctx, it)
		if err != nil {
			return nil, fail(ctx, "media item", err)
		}
		return &mediaItemOut{out}, nil
	})

	Register(api, acc, huma.Operation{
		OperationID: "media-poster", Method: http.MethodPost, Path: "/sites/{site}/media/{pid}/poster", Tags: tags,
		Summary:      "Set a video's poster frame from an image captured in the browser",
		Description:  "Needs media.manage, or media.upload when the caller uploaded the video.",
		MaxBodyBytes: 33 << 20,
	}, func(ctx context.Context, in *mediaPosterIn) (*mediaItemOut, error) {
		form := in.RawBody.Data()
		defer done(form.File)
		s, _ := SiteFrom(ctx)
		u, _ := UserFrom(ctx)
		// A poster changes live output: media.manage, or media.upload for the video's own uploader.
		target, err := d.Media.Get(ctx, s.ID, in.PID)
		if err != nil {
			return nil, d.uploadErr(ctx, err)
		}
		if target.CreatedBy != u.ID || u.ID == 0 {
			can, err := d.Authz.Can(ctx, u, s.ID, media.PermManage)
			if err != nil {
				return nil, fail(ctx, "media poster access", err)
			}
			if !can {
				return nil, problem(http.StatusForbidden, "forbidden", "not allowed")
			}
		}
		video, poster, fresh, err := d.Media.UploadPoster(ctx, in.PID, media.UploadInput{SiteID: s.ID, Name: form.File.Filename, Body: form.File, By: u.ID})
		if err != nil {
			return nil, d.uploadErr(ctx, err)
		}
		if fresh {
			d.Events.Publish(ctx, events.Event{Name: events.MediaUploaded, SiteID: s.ID, Media: poster.PID})
		}
		d.Events.Publish(ctx, events.Event{Name: events.MediaUpdated, SiteID: s.ID, Media: video.PID})
		out, err := d.mediaItem(ctx, video)
		if err != nil {
			return nil, fail(ctx, "media item", err)
		}
		return &mediaItemOut{out}, nil
	})
}
