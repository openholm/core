package adminapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/module"
	"openholm.com/core/preview"
	"openholm.com/core/site"
)

// previewTTLs are the lifetimes each token kind may be made with.
var previewTTLs = map[string]map[string]time.Duration{
	preview.KindPanel: {"1h": time.Hour},
	preview.KindShare: {"24h": 24 * time.Hour, "72h": 72 * time.Hour, "168h": 7 * 24 * time.Hour},
}

// PreviewLinkOut is a fresh preview link. The token in it is shown only this once.
type PreviewLinkOut struct {
	URL       string `json:"url" doc:"The draft on the site host: <site origin>/_preview/<token>"`
	ExpiresAt string `json:"expiresAt" doc:"UTC, 2006-01-02T15:04:05Z"`
}

// ShareLinkOut is a live share link of an entry; its token is not kept, so there is no URL.
type ShareLinkOut struct {
	ID            string `json:"id" doc:"Send it to revoke the link"`
	CreatedAt     string `json:"createdAt" doc:"UTC, 2006-01-02T15:04:05Z"`
	ExpiresAt     string `json:"expiresAt" doc:"UTC, 2006-01-02T15:04:05Z"`
	CreatedBy     *int64 `json:"createdBy"`
	CreatedByName string `json:"createdByName" doc:"Empty when the id is null or the account is gone"`
	ShowContact   bool   `json:"showContact" doc:"The guest sees the author's name and email on the page"`
	URL           string `json:"url,omitempty" doc:"The link again, for a caller who may share the entry, when the server can open its sealed token; absent for links made before that"`
}

type previewLinkResp struct{ Body PreviewLinkOut }
type shareLinksResp struct{ Body []ShareLinkOut }

type createPreviewIn struct {
	Site int64  `path:"site"`
	Type string `path:"type"`
	ID   string `path:"id"`
	Body struct {
		Kind string `json:"kind" enum:"panel,share" doc:"panel: the editor's preview, renewed by the editor; share: a link to pass around"`
		TTL  string `json:"ttl" enum:"1h,24h,72h,168h" doc:"panel takes 1h; share takes 24h, 72h or 168h (7 days)"`
		// A pointer: a missing field means true.
		ShowContact *bool `json:"showContact,omitempty" required:"false" doc:"share only: show the link author's name and email on the page; true when left out"`
	}
}

type revokePreviewIn struct {
	Site    int64  `path:"site"`
	Type    string `path:"type"`
	ID      string `path:"id"`
	TokenID string `path:"tokenId" maxLength:"100"`
}

func (d Deps) siteOrigin(host string) string {
	if d.SiteOrigin != nil {
		return d.SiteOrigin(host)
	}
	return site.Origin(host, "")
}

// previewCall resolves the type, the view permission and the entry on the site.
func previewCall(ctx context.Context, d Deps, typ, id string) (collCall, module.Entry, error) {
	c, err := newCollCall(ctx, d, typ)
	if err != nil {
		return collCall{}, module.Entry{}, err
	}
	if err := c.needView(); err != nil {
		return collCall{}, module.Entry{}, err
	}
	if c.def.Preview == nil {
		return collCall{}, module.Entry{}, problem(http.StatusNotFound, "not_found", "this type has no preview")
	}
	e, err := c.def.Impl.Get(ctx, c.site.ID, id)
	if err != nil {
		return collCall{}, module.Entry{}, c.entryErr(err)
	}
	return c, e, nil
}

func registerPreviewOps(api huma.API, d Deps, base string) {
	acc := Access{SiteMember: true}
	draft := Access{SiteMember: true, Token: TokenAllowed}
	tags := []string{"collections"}

	Register(api, draft, huma.Operation{
		OperationID: "entries-preview", Method: http.MethodPost, Path: base + "/{id}/preview", Tags: tags,
		Summary:       "A link rendering the entry's current draft on the site host; a share link needs the right to edit it",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *createPreviewIn) (*previewLinkResp, error) {
		c, e, err := previewCall(ctx, d, in.Type, in.ID)
		if err != nil {
			return nil, err
		}
		// A share link shows the draft to anyone holding it: only those who may edit the entry hand it out.
		if in.Body.Kind == preview.KindShare {
			if err := c.needEdit(e); err != nil {
				return nil, err
			}
			if err := c.needLocale(e.Locale); err != nil {
				return nil, err
			}
		}
		ttl, ok := previewTTLs[in.Body.Kind][in.Body.TTL]
		if !ok {
			return nil, problem(http.StatusUnprocessableEntity, "invalid_ttl", "this lifetime does not fit the kind",
				fieldErr("/ttl", "panel takes 1h; share takes 24h, 72h or 168h"))
		}
		showContact := in.Body.ShowContact == nil || *in.Body.ShowContact || in.Body.Kind != preview.KindShare
		raw, err := d.Previews.Create(ctx, c.site.ID, c.def.Type, in.ID, in.Body.Kind, ttl, c.user.ID, showContact)
		if err != nil {
			return nil, fail(ctx, "preview token", err)
		}
		tok, err := d.Previews.Resolve(ctx, raw, d.Now())
		if err != nil {
			return nil, fail(ctx, "preview token", err)
		}
		return &previewLinkResp{Body: PreviewLinkOut{
			URL:       d.siteOrigin(c.site.Host) + "/_preview/" + raw,
			ExpiresAt: tok.ExpiresAt.UTC().Format(timeLayout),
		}}, nil
	})

	Register(api, draft, huma.Operation{
		OperationID: "entries-previews", Method: http.MethodGet, Path: base + "/{id}/previews", Tags: tags,
		Summary: "The entry's live share links, newest first",
	}, func(ctx context.Context, in *entryPath) (*shareLinksResp, error) {
		c, e, err := previewCall(ctx, d, in.Type, in.ID)
		if err != nil {
			return nil, err
		}
		// A link in the list hands the draft out like a new one: only those who may share the entry get it. Any
		// failure of the check hides the links.
		canShare := c.needEdit(e) == nil && c.needLocale(e.Locale) == nil
		toks, err := d.Previews.List(ctx, c.site.ID, c.def.Type, in.ID)
		if err != nil {
			return nil, fail(ctx, "preview links", err)
		}
		var ids []int64
		for _, t := range toks {
			if t.CreatedBy != nil {
				ids = append(ids, *t.CreatedBy)
			}
		}
		names, err := d.Auth.UserNames(ctx, ids)
		if err != nil {
			return nil, fail(ctx, "user names", err)
		}
		out := make([]ShareLinkOut, len(toks))
		for i, t := range toks {
			out[i] = ShareLinkOut{
				ID: t.ID, CreatedAt: t.CreatedAt.UTC().Format(timeLayout), ExpiresAt: t.ExpiresAt.UTC().Format(timeLayout),
				CreatedBy: t.CreatedBy, ShowContact: t.ShowContact,
			}
			if t.Raw != "" && canShare {
				out[i].URL = d.siteOrigin(c.site.Host) + "/_preview/" + t.Raw
			}
			if t.CreatedBy != nil {
				out[i].CreatedByName = names[*t.CreatedBy]
			}
		}
		return &shareLinksResp{Body: out}, nil
	})

	Register(api, acc, huma.Operation{
		OperationID: "entries-preview-revoke", Method: http.MethodDelete, Path: base + "/{id}/previews/{tokenId}", Tags: tags,
		Summary: "Revoke a share link of the entry; needs the right to edit it", DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *revokePreviewIn) (*struct{}, error) {
		c, e, err := previewCall(ctx, d, in.Type, in.ID)
		if err != nil {
			return nil, err
		}
		if err := c.needEdit(e); err != nil {
			return nil, err
		}
		if err := c.needLocale(e.Locale); err != nil {
			return nil, err
		}
		// Only a live share link of this very entry can be revoked here.
		toks, err := d.Previews.List(ctx, c.site.ID, c.def.Type, in.ID)
		if err != nil {
			return nil, fail(ctx, "preview links", err)
		}
		found := false
		for _, t := range toks {
			found = found || t.ID == in.TokenID
		}
		if !found {
			return nil, problem(http.StatusNotFound, "not_found", "no such link")
		}
		if err := d.Previews.Revoke(ctx, c.site.ID, in.TokenID); err != nil {
			if errors.Is(err, preview.ErrNotFound) {
				return nil, problem(http.StatusNotFound, "not_found", "no such link")
			}
			return nil, fail(ctx, "revoke preview", err)
		}
		return nil, nil
	})
}
