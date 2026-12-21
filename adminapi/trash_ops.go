package adminapi

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
	"openholm.com/core/events"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

// The documents trash: one list per site over every collection type. Seeing a type's rows and restoring them needs
// its Delete permission; deleting forever a row with an entry that was live also needs Publish, as deleting it did.
// API tokens never reach it.

// TrashEntryOut is one language of a trash row.
type TrashEntryOut struct {
	ID      string `json:"id"`
	Locale  string `json:"locale"`
	Slug    string `json:"slug" doc:"Its address when it was moved to the trash"`
	Address string `json:"address" doc:"Its public path by that slug, with the language prefix the site uses (\"/uk/blog/hello\"); empty when the type gives none"`
	Title   string `json:"title"`
	Before  string `json:"before" enum:"published,changed,draft" doc:"What it was when moved to the trash: live, live with a newer draft, or a draft"`
}

// TrashItemOut is a trash row: a document, or one language of it, moved to the trash at once.
type TrashItemOut struct {
	Type          string          `json:"type" doc:"The collection type, e.g. pages.page"`
	TypeLabel     string          `json:"typeLabel" doc:"The type's name for one entry: a string key of the admin's dictionary; the text itself when it has none"`
	TrashID       string          `json:"trashId"`
	DocID         string          `json:"docId"`
	TrashedAt     string          `json:"trashedAt" doc:"UTC, 2006-01-02T15:04:05Z"`
	TrashedBy     int64           `json:"trashedBy"`
	TrashedByName string          `json:"trashedByName" doc:"Empty when the account is gone"`
	PurgeAt       string          `json:"purgeAt" doc:"When it is deleted forever, 30 days after trashedAt; UTC, 2006-01-02T15:04:05Z"`
	Entries       []TrashEntryOut `json:"entries" nullable:"false" doc:"Its languages, in locale order"`
}

// TrashOut is a site's trash as a person sees it.
type TrashOut struct {
	Items []TrashItemOut `json:"items" nullable:"false" doc:"The one moved to the trash last first; only the types the person may delete"`
}

type trashResp struct{ Body TrashOut }

// TrashRestoreItem names a trash row to restore.
type TrashRestoreItem struct {
	Type    string            `json:"type" minLength:"1" maxLength:"100"`
	TrashID string            `json:"trashId" minLength:"1" maxLength:"100"`
	Slugs   map[string]string `json:"slugs,omitempty" doc:"A new address by entry id, for an address another page took meanwhile"`
}

// TrashPurgeItem names a trash row to delete forever.
type TrashPurgeItem struct {
	Type    string `json:"type" minLength:"1" maxLength:"100"`
	TrashID string `json:"trashId" minLength:"1" maxLength:"100"`
}

type trashRestoreIn struct {
	Site int64 `path:"site"`
	Body struct {
		Items []TrashRestoreItem `json:"items" minItems:"1" maxItems:"200"`
	}
}

type trashPurgeIn struct {
	Site int64 `path:"site"`
	Body struct {
		Items []TrashPurgeItem `json:"items" minItems:"1" maxItems:"200"`
	}
}

// TakenOut is an address a restore cannot take back, with the next free one.
type TakenOut struct {
	EntryID  string `json:"entryId"`
	Locale   string `json:"locale"`
	Slug     string `json:"slug"`
	Proposed string `json:"proposed"`
}

// TrashResult is what an action did to one trash row: ok, or a code.
type TrashResult struct {
	TrashID string `json:"trashId"`
	OK      bool   `json:"ok"`
	// conflict: an address (taken) or a language (localesTaken) of the row is taken now, nothing was restored;
	// forbidden: the person may not; not_found: no such row (or type) on the site; invalid: a slug given is not a
	// valid address (errors); failed: the server failed, try again.
	Code         string     `json:"code,omitempty" enum:"conflict,forbidden,not_found,invalid,failed"`
	Taken        []TakenOut `json:"taken,omitempty" nullable:"false" doc:"conflict: the addresses taken, each with a proposed free one"`
	LocalesTaken []string   `json:"localesTaken,omitempty" nullable:"false" doc:"conflict: the languages of the row that the document has again outside the trash"`
	Errors       []IssueOut `json:"errors,omitempty" nullable:"false" doc:"invalid: the slugs refused, at /slugs/<entry id>"`
}

// TrashResultsOut is the outcome of a restore or a purge, row by row, in the order asked.
type TrashResultsOut struct {
	Results []TrashResult `json:"results" nullable:"false"`
}

type trashResultsResp struct{ Body TrashResultsOut }

// TrashEmptyOut is the outcome of emptying the trash.
type TrashEmptyOut struct {
	Purged  int `json:"purged" doc:"Rows deleted forever"`
	Skipped int `json:"skipped" doc:"Rows left: they hold an entry that was live and the person may not publish"`
}

type trashEmptyResp struct{ Body TrashEmptyOut }

// trashTypes are the collection calls of the types on the call's site whose Delete permission the person holds: the
// types whose trash they see.
func trashTypes(ctx context.Context, d Deps, u auth.User, st site.Site) ([]collCall, error) {
	var out []collCall
	for _, def := range d.collections() {
		c, code, err := trashType(ctx, d, u, st, def.Type)
		if err != nil {
			return nil, err
		}
		if code == "" {
			out = append(out, c)
		}
	}
	return out, nil
}

// trashType is the collection call of type typ when the person may handle its trash; otherwise code says why not
// (not_found: no such type on the site, its module is off; forbidden: no Delete permission).
func trashType(ctx context.Context, d Deps, u auth.User, st site.Site, typ string) (collCall, string, error) {
	for _, def := range d.collections() {
		if def.Type != typ {
			continue
		}
		if on, err := d.moduleOn(ctx, st.ID, OwnedCollection, typ); err != nil {
			return collCall{}, "", fail(ctx, "module switch", err)
		} else if !on {
			return collCall{}, "not_found", nil
		}
		c := collCall{ctx: ctx, d: d, def: def, user: u, site: st, scope: &localeScope{}}
		ok, err := c.can(def.Perms.Delete)
		if err != nil {
			return collCall{}, "", err
		}
		if !ok {
			return collCall{}, "forbidden", nil
		}
		return c, "", nil
	}
	return collCall{}, "not_found", nil
}

// wasLive reports whether a trash row holds an entry that was live when it was trashed.
func wasLive(row module.TrashedDoc) bool {
	return slices.ContainsFunc(row.Entries, func(e module.TrashedEntry) bool { return e.Before != "draft" })
}

// rowScope says "locale_scope" when a language of the trash row is outside the person's languages (restoring or
// erasing the row changes it), else ""; an error is a limit that could not be read.
func (c collCall) rowScope(row module.TrashedDoc) (string, error) {
	for _, e := range row.Entries {
		if err := c.needLocale(e.Locale); err != nil {
			var p *Problem
			if errors.As(err, &p) && p.Code == "locale_scope" {
				return p.Code, nil
			}
			return "", err
		}
	}
	return "", nil
}

// trashScope is rowScope of the row trashID of type typ; a row that is not there is left to the operation to answer.
func (c collCall) trashScope(types *typeCache, typ, trashID string) (string, error) {
	row, ok, err := types.row(typ, trashID)
	if err != nil {
		return "", fail(c.ctx, "trash", err)
	}
	if !ok {
		return "", nil
	}
	return c.rowScope(row)
}

// purge deletes the trash row trashID forever and announces content.deleted for each entry erased.
func (c collCall) purge(trashID string) error {
	gone, err := c.def.Impl.PurgeTrash(c.ctx, c.site.ID, trashID)
	if err != nil {
		return err
	}
	for _, e := range gone {
		c.emit(events.ContentDeleted, e)
	}
	return nil
}

// typeCache resolves the type of each item of a bulk action once.
type typeCache struct {
	ctx  context.Context
	d    Deps
	u    auth.User
	st   site.Site
	seen map[string]typeHit
}

type typeHit struct {
	c    collCall
	code string
	rows []module.TrashedDoc // the type's trash, read when a purge first asks
	read bool
}

func newTypeCache(ctx context.Context, d Deps) *typeCache {
	u, _ := UserFrom(ctx)
	st, _ := SiteFrom(ctx)
	return &typeCache{ctx: ctx, d: d, u: u, st: st, seen: map[string]typeHit{}}
}

func (t *typeCache) get(typ string) (typeHit, error) {
	if h, ok := t.seen[typ]; ok {
		return h, nil
	}
	c, code, err := trashType(t.ctx, t.d, t.u, t.st, typ)
	if err != nil {
		return typeHit{}, err
	}
	h := typeHit{c: c, code: code}
	t.seen[typ] = h
	return h, nil
}

// row finds the trash row trashID of type typ; false when there is none.
func (t *typeCache) row(typ, trashID string) (module.TrashedDoc, bool, error) {
	h := t.seen[typ]
	if !h.read {
		rows, err := h.c.def.Impl.Trash(t.ctx, t.st.ID)
		if err != nil {
			return module.TrashedDoc{}, false, err
		}
		h.rows, h.read = rows, true
		t.seen[typ] = h
	}
	i := slices.IndexFunc(h.rows, func(r module.TrashedDoc) bool { return r.TrashID == trashID })
	if i < 0 {
		return module.TrashedDoc{}, false, nil
	}
	return h.rows[i], true, nil
}

// restoreResult maps what RestoreTrash returned to a result; restored entries are announced as saved drafts.
func restoreResult(c collCall, trashID string, restored []module.Entry, err error) TrashResult {
	r := TrashResult{TrashID: trashID}
	var rc *module.RestoreConflictError
	var vp *module.ValidationError
	var vv module.ValidationError
	switch {
	case err == nil:
		for _, e := range restored {
			c.emit(events.ContentSaved, e)
		}
		r.OK = true
	case errors.As(err, &rc):
		r.Code = "conflict"
		for _, t := range rc.Taken {
			r.Taken = append(r.Taken, TakenOut{EntryID: t.EntryID, Locale: t.Locale, Slug: t.Slug, Proposed: t.Proposed})
		}
		r.LocalesTaken = rc.LocalesTaken
	case errors.Is(err, module.ErrEntryNotFound):
		r.Code = "not_found"
	case errors.As(err, &vp), errors.As(err, &vv):
		if vp != nil {
			vv = *vp
		}
		r.Code = "invalid"
		for _, f := range vv.Errors {
			r.Errors = append(r.Errors, IssueOut{Pointer: f.Pointer, Message: f.Message})
		}
	default:
		slog.ErrorContext(c.ctx, "adminapi: trash restore", "type", c.def.Type, "trash", trashID, "err", err)
		r.Code = "failed"
	}
	return r
}

func registerTrashOps(api huma.API, d Deps) {
	const base = "/sites/{site}/trash"
	acc := Access{SiteMember: true} // the handlers check each type's permissions; never a token
	tags := []string{"trash"}

	Register(api, acc, huma.Operation{
		OperationID: "trash-list", Method: http.MethodGet, Path: base, Tags: tags,
		Summary: "The site's trash: what was deleted in the last 30 days, of the types the person may delete, the one deleted last first",
	}, func(ctx context.Context, _ *siteParam) (*trashResp, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		types, err := trashTypes(ctx, d, u, st)
		if err != nil {
			return nil, err
		}
		type item struct {
			def module.CollectionDef
			c   collCall
			row module.TrashedDoc
		}
		var rows []item
		var ids []int64
		seen := map[int64]bool{}
		for _, c := range types {
			list, err := c.def.Impl.Trash(ctx, st.ID)
			if err != nil {
				return nil, fail(ctx, "trash", err)
			}
			for _, r := range list {
				rows = append(rows, item{c.def, c, r})
				if !seen[r.TrashedBy] {
					seen[r.TrashedBy] = true
					ids = append(ids, r.TrashedBy)
				}
			}
		}
		names, err := d.Auth.UserNames(ctx, ids)
		if err != nil {
			return nil, fail(ctx, "user names", err)
		}
		slices.SortStableFunc(rows, func(a, b item) int {
			return cmp.Or(b.row.TrashedAt.Compare(a.row.TrashedAt), cmp.Compare(b.row.TrashID, a.row.TrashID))
		})
		out := TrashOut{Items: make([]TrashItemOut, 0, len(rows))}
		ts := func(t time.Time) string { return t.UTC().Format(timeLayout) }
		for _, r := range rows {
			it := TrashItemOut{
				Type: r.def.Type, TypeLabel: cmp.Or(r.def.Labels.Singular, r.def.Label), TrashID: r.row.TrashID, DocID: r.row.DocID,
				TrashedAt: ts(r.row.TrashedAt), TrashedBy: r.row.TrashedBy, TrashedByName: names[r.row.TrashedBy],
				PurgeAt: ts(r.row.TrashedAt.Add(module.TrashDays * 24 * time.Hour)), Entries: make([]TrashEntryOut, len(r.row.Entries)),
			}
			as := make([]module.Entry, len(r.row.Entries))
			for i, e := range r.row.Entries {
				as[i] = module.Entry{ID: e.ID, DocID: r.row.DocID, SiteID: st.ID, Locale: e.Locale, Slug: e.Slug}
			}
			addrs := r.c.addresses(as)
			for i, e := range r.row.Entries {
				it.Entries[i] = TrashEntryOut{ID: e.ID, Locale: e.Locale, Slug: e.Slug, Address: addrs[i], Title: e.Title, Before: e.Before}
			}
			out.Items = append(out.Items, it)
		}
		return &trashResp{Body: out}, nil
	})

	Register(api, acc, huma.Operation{
		OperationID: "trash-restore", Method: http.MethodPost, Path: base + "/restore", Tags: tags,
		Summary: "Bring trash rows back as drafts (nothing goes live), each whole or not at all",
		Description: "Each row is restored on its own. A row whose address another page took meanwhile, or whose language the document " +
			"has again, is refused with code conflict and stays in the trash; send it again with slugs to give it new addresses.",
	}, func(ctx context.Context, in *trashRestoreIn) (*trashResultsResp, error) {
		types := newTypeCache(ctx, d)
		out := TrashResultsOut{Results: []TrashResult{}}
		seen := map[[2]string]bool{}
		for _, it := range in.Body.Items {
			if seen[[2]string{it.Type, it.TrashID}] {
				continue
			}
			seen[[2]string{it.Type, it.TrashID}] = true
			h, err := types.get(it.Type)
			if err != nil {
				return nil, err
			}
			if h.code != "" {
				out.Results = append(out.Results, TrashResult{TrashID: it.TrashID, Code: h.code})
				continue
			}
			if code, err := h.c.trashScope(types, it.Type, it.TrashID); err != nil {
				return nil, err
			} else if code != "" {
				out.Results = append(out.Results, TrashResult{TrashID: it.TrashID, Code: code})
				continue
			}
			restored, err := h.c.def.Impl.RestoreTrash(ctx, h.c.site.ID, it.TrashID, it.Slugs, h.c.user.ID)
			out.Results = append(out.Results, restoreResult(h.c, it.TrashID, restored, err))
		}
		return &trashResultsResp{Body: out}, nil
	})

	Register(api, acc, huma.Operation{
		OperationID: "trash-purge", Method: http.MethodPost, Path: base + "/purge", Tags: tags,
		Summary: "Delete trash rows forever, at once and with their history; a row with an entry that was live also needs the publish permission",
	}, func(ctx context.Context, in *trashPurgeIn) (*trashResultsResp, error) {
		types := newTypeCache(ctx, d)
		out := TrashResultsOut{Results: []TrashResult{}}
		seen := map[[2]string]bool{}
		for _, it := range in.Body.Items {
			if seen[[2]string{it.Type, it.TrashID}] {
				continue
			}
			seen[[2]string{it.Type, it.TrashID}] = true
			r := TrashResult{TrashID: it.TrashID}
			h, err := types.get(it.Type)
			if err != nil {
				return nil, err
			}
			if h.code != "" {
				r.Code = h.code
				out.Results = append(out.Results, r)
				continue
			}
			row, ok, err := types.row(it.Type, it.TrashID)
			if err != nil {
				return nil, fail(ctx, "trash", err)
			}
			if !ok {
				r.Code = "not_found"
				out.Results = append(out.Results, r)
				continue
			}
			if code, err := h.c.rowScope(row); err != nil {
				return nil, err
			} else if code != "" {
				r.Code = code
				out.Results = append(out.Results, r)
				continue
			}
			if wasLive(row) {
				may, err := h.c.can(h.c.def.Perms.Publish)
				if err != nil {
					return nil, err
				}
				if !may {
					r.Code = "forbidden"
					out.Results = append(out.Results, r)
					continue
				}
			}
			switch err := h.c.purge(it.TrashID); {
			case err == nil:
				r.OK = true
			case errors.Is(err, module.ErrEntryNotFound):
				r.Code = "not_found"
			default:
				slog.ErrorContext(ctx, "adminapi: trash purge", "type", it.Type, "trash", it.TrashID, "err", err)
				r.Code = "failed"
			}
			out.Results = append(out.Results, r)
		}
		return &trashResultsResp{Body: out}, nil
	})

	Register(api, acc, huma.Operation{
		OperationID: "trash-empty", Method: http.MethodPost, Path: base + "/empty", Tags: tags,
		Summary: "Delete forever every trash row the person may: rows with an entry that was live need the publish permission, the others are skipped",
	}, func(ctx context.Context, _ *siteParam) (*trashEmptyResp, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		types, err := trashTypes(ctx, d, u, st)
		if err != nil {
			return nil, err
		}
		var out TrashEmptyOut
		for _, c := range types {
			rows, err := c.def.Impl.Trash(ctx, st.ID)
			if err != nil {
				return nil, fail(ctx, "trash", err)
			}
			mayPublish, err := c.can(c.def.Perms.Publish)
			if err != nil {
				return nil, err
			}
			for _, r := range rows {
				if wasLive(r) && !mayPublish {
					out.Skipped++
					continue
				}
				if code, err := c.rowScope(r); err != nil {
					return nil, err
				} else if code != "" {
					out.Skipped++ // a language the person may not change
					continue
				}
				switch err := c.purge(r.TrashID); {
				case err == nil:
					out.Purged++
				case errors.Is(err, module.ErrEntryNotFound):
					// purged meanwhile
				default:
					return nil, fail(ctx, "trash purge", err)
				}
			}
		}
		return &trashEmptyResp{Body: out}, nil
	})
}

// trashCount is the number of trash rows the person sees on the site, for the menu; 0 for an API token, which never
// opens the trash. A count that cannot be read is 0: the menu matters more than its item.
func (d Deps) trashCount(ctx context.Context, u auth.User, st site.Site) int {
	if _, tok := TokenFrom(ctx); tok {
		return 0
	}
	types, err := trashTypes(ctx, d, u, st)
	if err != nil {
		slog.ErrorContext(ctx, "adminapi: manifest trash", "err", err)
		return 0
	}
	n := 0
	for _, c := range types {
		rows, err := c.def.Impl.Trash(ctx, st.ID)
		if err != nil {
			slog.ErrorContext(ctx, "adminapi: manifest trash", "type", c.def.Type, "err", err)
			continue
		}
		n += len(rows)
	}
	return n
}
