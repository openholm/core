package adminapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/events"
	"openholm.com/core/media"
)

type fromURLIn struct {
	Site int64 `path:"site"`
	Body struct {
		URL string `json:"url" maxLength:"2048" doc:"An https address of a file on the public internet"`
	}
}

// Messages of the refusals; the admin shows its own copy by code.
const (
	msgURLRefused = "Use an https address of a file on the public internet"
	msgURLFailed  = "The file could not be fetched from this address"
)

// registerFromURL adds "From URL": the file is copied into the library, its credit filled with the source host in
// every language of the site that has none.
func registerFromURL(api huma.API, d Deps) {
	Register(api, Access{SitePerm: media.PermUpload, Token: TokenAllowed}, huma.Operation{
		OperationID: "media-from-url", Method: http.MethodPost, Path: "/sites/{site}/media/from-url", Tags: []string{"media"},
		Summary:       "Copy a file from an https address into the site's library",
		Description:   "422 url_refused for an address that is not https or not public (also after redirects), url_failed when the fetch fails; otherwise the answers of an upload.",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *fromURLIn) (*mediaItemOut, error) {
		s, _ := SiteFrom(ctx)
		u, _ := UserFrom(ctx)
		name, body, err := media.Fetch(ctx, d.FetchURL, in.Body.URL)
		var status *media.StatusError
		switch {
		case errors.Is(err, media.ErrURLRefused):
			return nil, problem(http.StatusUnprocessableEntity, "url_refused", msgURLRefused, fieldErr("/url", msgURLRefused))
		case errors.As(err, &status):
			return nil, problem(http.StatusUnprocessableEntity, "url_failed", msgURLFailed, fieldErr("/url", fmt.Sprintf("%s (HTTP %d)", msgURLFailed, status.Status)))
		case errors.Is(err, media.ErrURLFailed):
			return nil, problem(http.StatusUnprocessableEntity, "url_failed", msgURLFailed, fieldErr("/url", msgURLFailed))
		case err != nil:
			return nil, d.uploadErr(ctx, err)
		}
		defer body.Close()
		// The body streams into the upload, which stops past media.MaxSize. A read that broke off (the timeout,
		// a reset, a body shorter than announced) is the fetch failing, whatever the upload made of it.
		it, err := d.Media.Upload(ctx, media.UploadInput{SiteID: s.ID, Name: name, Body: body, By: u.ID})
		if err != nil && media.ReadErr(body) != nil && !errors.Is(err, media.ErrTooLarge) {
			return nil, problem(http.StatusUnprocessableEntity, "url_failed", msgURLFailed, fieldErr("/url", msgURLFailed))
		}
		if err != nil {
			return nil, d.uploadErr(ctx, err)
		}
		// Fetch accepted the address, so it parses.
		src, _ := url.Parse(strings.TrimSpace(in.Body.URL))
		locales := make([]string, len(s.Locales))
		for i, l := range s.Locales {
			locales[i] = l.Code
		}
		// The file is stored: a missing credit is not worth refusing it.
		if err := d.Media.SetCredit(ctx, it, locales, src.Hostname()); err != nil {
			slog.ErrorContext(ctx, "media: credit of a file from a URL", "pid", it.PID, "err", err)
		}
		d.Events.Publish(ctx, events.Event{Name: events.MediaUploaded, SiteID: s.ID, Media: it.PID})
		out, err := d.mediaItem(ctx, it)
		if err != nil {
			return nil, fail(ctx, "media item", err)
		}
		return &mediaItemOut{out}, nil
	})
}
