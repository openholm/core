package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/events"
	"openholm.com/core/media"
	"openholm.com/core/module"
)

// MediaUse is one place a file is used (the file's "Where used" list).
type MediaUse struct {
	Owner   string `json:"owner" enum:"entry,setting,poster" doc:"An entry's field, a settings value, or a video's poster frame"`
	Type    string `json:"type" doc:"entry: the collection type"`
	Doc     string `json:"doc" doc:"entry: the document id; setting: the settings group; poster: the video's pid"`
	Entry   string `json:"entry" doc:"entry: the entry (one language of the document)"`
	Locale  string `json:"locale"`
	Title   string `json:"title" doc:"entry: the page's title; poster: the video's name"`
	Status  string `json:"status" doc:"entry: draft or published"`
	Changed bool   `json:"changed" doc:"entry: live, and its draft differs from the live copy"`
	Path    string `json:"path" doc:"JSON pointer of the media value: /fields/cover, /blocks/2/data/image, /settings/general/logo"`
	Field   string `json:"field" doc:"The field's title, the block type's label, or the setting's key"`
	Alt     string `json:"alt" doc:"The use's alt text (the draft's when the use is in the draft)"`
	InDraft bool   `json:"inDraft"`
	InLive  bool   `json:"inLive"`
	Version string `json:"version" doc:"entry: the entry's version, to send back with an alt"`
	Trashed bool   `json:"trashed" doc:"entry: the page is in the trash; only its title (when the person may open the trash) and where it is are told"`
	// Restricted: a use in a type the caller may not view; only owner, type, locale and the draft/live flags are told.
	Restricted bool `json:"restricted" doc:"A use the caller may not open: only owner, type, locale, inDraft and inLive are set"`
}

type mediaUsesOut struct {
	Body []MediaUse `nullable:"false"`
}

type useAltIn struct {
	Site int64  `path:"site"`
	PID  string `path:"pid"`
	Body struct {
		Type    string `json:"type" minLength:"1" maxLength:"100" doc:"The entry's collection type, as Where used lists it"`
		Entry   string `json:"entry" minLength:"1" maxLength:"100"`
		Path    string `json:"path" minLength:"1" maxLength:"500" doc:"The use's path, as Where used lists it"`
		Alt     string `json:"alt" maxLength:"300"`
		Version string `json:"version" maxLength:"100" doc:"The entry's version as loaded: another is 409 changed"`
	}
}

type mediaUseOut struct{ Body MediaUse }

// changedErr is the answer to an alt written on a version of the page that is no longer its draft.
func changedErr() error {
	return problem(http.StatusConflict, "changed", "page changed, reload")
}

// registerUsesOps adds Where used for any role on the site, and the alt of a use, written into the draft of its
// entry: media.upload and the right to edit that entry.
func registerUsesOps(api huma.API, d Deps) {
	tags := []string{"media"}

	Register(api, Access{SiteMember: true, Token: TokenAllowed}, huma.Operation{
		OperationID: "media-uses", Method: http.MethodGet, Path: "/sites/{site}/media/{pid}/uses", Tags: tags,
		Summary: "Where the file is used: entries (with title and status), settings, videos it is the poster of",
	}, func(ctx context.Context, in *mediaFileIn) (*mediaUsesOut, error) {
		it, err := d.siteFile(ctx, in.PID)
		if err != nil {
			return nil, err
		}
		us, err := d.Media.Uses(ctx, it)
		if err != nil {
			return nil, fail(ctx, "media uses", err)
		}
		return &mediaUsesOut{d.useOuts(ctx, us)}, nil
	})

	Register(api, Access{SitePerm: media.PermUpload}, huma.Operation{
		OperationID: "media-use-alt", Method: http.MethodPut, Path: "/sites/{site}/media/{pid}/uses/alt", Tags: tags,
		Summary: "Set the alt text of one use, in the draft of its entry",
		Description: "Saved to the draft; it goes live at the page's next publish. version is the entry's as loaded: " +
			"another is 409 changed (page changed, reload).",
	}, func(ctx context.Context, in *useAltIn) (*mediaUseOut, error) {
		b := in.Body
		it, err := d.siteFile(ctx, in.PID)
		if err != nil {
			return nil, err
		}
		us, err := d.Media.Uses(ctx, it)
		if err != nil {
			return nil, fail(ctx, "media uses", err)
		}
		i := slices.IndexFunc(us, func(u media.Use) bool { return u.Owner == "entry" && u.Type == b.Type && u.EntryID == b.Entry })
		if i < 0 {
			return nil, problem(http.StatusNotFound, "not_used", "the file is not used there")
		}
		c, err := newCollCall(ctx, d, us[i].Type)
		if err != nil {
			return nil, err
		}
		e, err := c.def.Impl.Get(ctx, c.site.ID, b.Entry)
		if err != nil {
			return nil, c.entryErr(err)
		}
		if err := c.needEdit(e); err != nil {
			return nil, err
		}
		if err := c.needLocale(e.Locale); err != nil {
			return nil, err
		}
		if e.Version != b.Version {
			return nil, changedErr()
		}
		// The draft decides: the path must hold this file as a use that carries alt text.
		if !holdsAltUse(c.refs(e.Fields, e.Blocks), b.Path, it.PID) {
			return nil, problem(http.StatusNotFound, "not_used", "the file is not used there")
		}
		alts := map[string]string{b.Path: strings.TrimSpace(b.Alt)}
		fields, fc, ferr := media.WithAlts(e.Fields, "/fields", alts)
		blocks, bc, berr := media.WithAlts(e.Blocks, "/blocks", alts)
		if err := errors.Join(ferr, berr); err != nil {
			return nil, fail(ctx, "media use alt", err)
		}
		if fc || bc {
			e, err = c.def.Impl.Update(ctx, e.ID, module.SaveInput{
				SiteID: c.site.ID, Locale: e.Locale, Slug: e.Slug, Fields: fields, Blocks: blocks, Version: b.Version, By: c.user.ID,
			})
			if errors.Is(err, module.ErrConflict) || errors.As(err, new(module.ConflictError)) {
				return nil, changedErr()
			}
			if err != nil {
				return nil, c.entryErr(err)
			}
			c.emit(events.ContentSaved, e)
		}
		return &mediaUseOut{c.useOut(media.Use{Owner: "entry", Type: c.def.Type, DocID: e.DocID, EntryID: e.ID, Locale: e.Locale,
			Path: b.Path, InDraft: true, InLive: us[i].InLive}, e)}, nil
	})
}

// useOuts describes uses for the admin, each entry read once through its collection. A use in a type the caller may
// not view tells nothing of its entry; an entry that cannot be read keeps what the index knows.
func (d Deps) useOuts(ctx context.Context, us []media.Use) []MediaUse {
	out := make([]MediaUse, 0, len(us))
	type key struct{ typ, id string }
	type typeCall struct {
		c    *collCall
		view bool
	}
	calls := map[string]typeCall{}
	entries := map[key]*module.Entry{}
	trashed := map[string]trashedIndex{}
	for _, u := range us {
		switch u.Owner {
		case media.OwnerPoster:
			out = append(out, MediaUse{Owner: u.Owner, Doc: u.DocID, Title: u.Name, InDraft: true, InLive: true})
			continue
		case "setting":
			group, field := settingOf(u.Path)
			out = append(out, MediaUse{Owner: u.Owner, Doc: group, Path: u.Path, Field: field, InDraft: u.InDraft, InLive: u.InLive})
			continue
		}
		tc, ok := calls[u.Type]
		if !ok {
			if cc, err := newCollCall(ctx, d, u.Type); err == nil {
				tc = typeCall{c: &cc, view: cc.canView()}
			}
			calls[u.Type] = tc
		}
		if tc.c != nil && !tc.view {
			out = append(out, MediaUse{Owner: u.Owner, Type: u.Type, Locale: u.Locale, InDraft: u.InDraft, InLive: u.InLive, Restricted: true})
			continue
		}
		k := key{u.Type, u.EntryID}
		e, ok := entries[k]
		if !ok && tc.c != nil {
			got, err := tc.c.def.Impl.Get(ctx, tc.c.site.ID, u.EntryID)
			if err == nil {
				e = &got
			} else if !errors.Is(err, module.ErrEntryNotFound) {
				slog.ErrorContext(ctx, "adminapi: media uses", "entry", u.EntryID, "err", err)
			}
			entries[k] = e
		}
		if tc.c != nil && e == nil {
			// Not among the live entries: it may be in the trash, where the index keeps its uses.
			ti, ok := trashed[u.Type]
			if !ok {
				ti = tc.c.trashedIndex()
				trashed[u.Type] = ti
			}
			if te, in := ti.entries[u.EntryID]; in {
				use := MediaUse{Owner: u.Owner, Type: u.Type, Doc: te.doc, Entry: u.EntryID, Locale: u.Locale, Path: u.Path,
					InDraft: u.InDraft, InLive: u.InLive, Trashed: true}
				if ti.mayOpen {
					use.Title = te.title
				}
				out = append(out, use)
				continue
			}
		}
		if tc.c == nil || e == nil {
			out = append(out, MediaUse{Owner: u.Owner, Type: u.Type, Doc: u.DocID, Entry: u.EntryID, Locale: u.Locale, Path: u.Path,
				InDraft: u.InDraft, InLive: u.InLive})
			continue
		}
		out = append(out, tc.c.useOut(u, *e))
	}
	return out
}

// trashedIndex tells which entries of a type are in the trash of the site: by entry id, with the document and the title.
// mayOpen: the person may open the trash of the type (its Delete permission), so their titles may be told.
type trashedIndex struct {
	entries map[string]trashedRef
	mayOpen bool
}

type trashedRef struct{ doc, title string }

// trashedIndex reads the trash of the call's type; a trash that cannot be read is logged and holds nothing.
func (c collCall) trashedIndex() trashedIndex {
	ti := trashedIndex{entries: map[string]trashedRef{}}
	rows, err := c.def.Impl.Trash(c.ctx, c.site.ID)
	if err != nil {
		slog.ErrorContext(c.ctx, "adminapi: media uses trash", "type", c.def.Type, "err", err)
		return ti
	}
	for _, r := range rows {
		for _, e := range r.Entries {
			ti.entries[e.ID] = trashedRef{doc: r.DocID, title: e.Title}
		}
	}
	if len(ti.entries) > 0 {
		ti.mayOpen, err = c.can(c.def.Perms.Delete)
		if err != nil {
			slog.ErrorContext(c.ctx, "adminapi: media uses trash access", "type", c.def.Type, "err", err)
		}
	}
	return ti
}

// canView reports whether the caller may view entries of the call's type (the needView rule); a failure is logged
// and counts as no.
func (c collCall) canView() bool {
	for _, p := range []string{c.def.Perms.Edit, c.def.Perms.EditOwn} {
		if p == "" {
			continue
		}
		ok, err := userCan(c.ctx, c.d, c.user, c.site.ID, p)
		if err != nil {
			slog.ErrorContext(c.ctx, "adminapi: media uses access", "type", c.def.Type, "err", err)
			return false
		}
		if ok {
			return true
		}
	}
	return false
}

// useOut describes the use u of entry e of the call's type.
func (c collCall) useOut(u media.Use, e module.Entry) MediaUse {
	fields, blocks := e.Fields, e.Blocks
	if !u.InDraft && e.Live != nil {
		fields, blocks = e.Live.Fields, e.Live.Blocks
	}
	alt := media.AltAt(fields, "/fields", u.Path)
	if strings.HasPrefix(u.Path, "/blocks/") {
		alt = media.AltAt(blocks, "/blocks", u.Path)
	}
	return MediaUse{Owner: u.Owner, Type: c.def.Type, Doc: e.DocID, Entry: e.ID, Locale: e.Locale, Title: entryTitle(c.def, e),
		Status: e.Status, Changed: e.Changed, Path: u.Path, Field: fieldLabel(c.def, c.d.themeIDs(c.site.Theme), fields, blocks, u.Path), Alt: alt, InDraft: u.InDraft,
		InLive: u.InLive, Version: e.Version}
}

// entryTitle is the title the admin shows for e.
func entryTitle(def module.CollectionDef, e module.Entry) string {
	if e.Title != "" {
		return e.Title
	}
	return titleOf(e.Fields, def.TitleField)
}

// fieldLabel names the field holding a use at path: the field's schema title (else its key) or the block type's
// label on any of themes (else its type).
func fieldLabel(def module.CollectionDef, themes []string, fields, blocks json.RawMessage, path string) string {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) < 2 {
		return ""
	}
	switch parts[0] {
	case "fields":
		var sch struct {
			Properties map[string]struct {
				Title string `json:"title"`
			} `json:"properties"`
		}
		if json.Unmarshal(def.Fields, &sch) == nil && sch.Properties[parts[1]].Title != "" {
			return sch.Properties[parts[1]].Title
		}
		return parts[1]
	case "blocks":
		var bs []struct {
			Type string `json:"type"`
		}
		i, err := strconv.Atoi(parts[1])
		if err != nil || json.Unmarshal(blocks, &bs) != nil || i < 0 || i >= len(bs) {
			return ""
		}
		if b, ok := BlockSchemas(def, themes)[bs[i].Type]; ok && b.Label != "" {
			return b.Label
		}
		return bs[i].Type
	}
	return ""
}

// settingOf splits a settings use's path /settings/<group>/<key>… into the group and the key.
func settingOf(path string) (group, field string) {
	parts := strings.Split(strings.TrimPrefix(path, "/settings/"), "/")
	if len(parts) < 2 {
		return parts[0], ""
	}
	return parts[0], parts[1]
}

// holdsAltUse reports whether refs (an entry's draft) hold file pid at path as a use that carries alt text.
func holdsAltUse(refs []media.Ref, path, pid string) bool {
	return slices.ContainsFunc(refs, func(r media.Ref) bool {
		return r.Path == path && r.PID == pid && !r.Dark && !r.Link && !r.Loose
	})
}

// fillDefaultAlt fills the new default alt of it in each of locales into the uses that have none yet, in the drafts
// of their entries, each through its collection with the entry's version and announced like any draft write. A use
// the caller may not edit, or whose entry changed meanwhile, is listed; a failure is logged and listed.
func (d Deps) fillDefaultAlt(ctx context.Context, it media.Item, locales []string) []UnfilledUse {
	out := []UnfilledUse{}
	if len(locales) == 0 {
		return out
	}
	det, err := d.Media.Details(ctx, it)
	if err != nil {
		slog.ErrorContext(ctx, "adminapi: default alt", "pid", it.PID, "err", err)
		return out
	}
	us, err := d.Media.Uses(ctx, it)
	if err != nil {
		slog.ErrorContext(ctx, "adminapi: default alt", "pid", it.PID, "err", err)
		return out
	}
	type key struct{ typ, id string }
	var order []key
	paths := map[key][]string{}
	for _, u := range us {
		if u.Owner != "entry" || !u.AltEmpty || !u.InDraft || !slices.Contains(locales, u.Locale) {
			continue
		}
		k := key{u.Type, u.EntryID}
		if _, ok := paths[k]; !ok {
			order = append(order, k)
		}
		paths[k] = append(paths[k], u.Path)
	}
	for _, k := range order {
		miss := UnfilledUse{Type: k.typ, Entry: k.id, Reason: "failed"}
		c, err := newCollCall(ctx, d, k.typ)
		if err != nil {
			continue // a type no longer registered: its uses are not shown as editable anywhere
		}
		e, err := c.def.Impl.Get(ctx, c.site.ID, k.id)
		if errors.Is(err, module.ErrEntryNotFound) {
			continue // gone meanwhile
		}
		if err != nil {
			slog.ErrorContext(ctx, "adminapi: default alt", "entry", k.id, "err", err)
			out = append(out, miss)
			continue
		}
		miss.Locale = e.Locale
		if c.needEdit(e) != nil || c.needLocale(e.Locale) != nil { // a limit that cannot be read counts as refused
			miss.Reason = "forbidden" // no title: the caller may not open it
			out = append(out, miss)
			continue
		}
		miss.Title = entryTitle(c.def, e)
		// The index may be stale (a save whose index update has not landed): only a path the draft still holds this
		// file at, as a use with alt text, is filled; never another file's empty alt.
		refs := c.refs(e.Fields, e.Blocks)
		alts := map[string]string{}
		for _, p := range paths[k] {
			if holdsAltUse(refs, p, it.PID) {
				alts[p] = det.Text[e.Locale].Alt
			}
		}
		if len(alts) == 0 {
			continue // no longer used there
		}
		fields, fc, ferr := media.FillAlts(e.Fields, "/fields", alts)
		blocks, bc, berr := media.FillAlts(e.Blocks, "/blocks", alts)
		if err := errors.Join(ferr, berr); err != nil {
			slog.ErrorContext(ctx, "adminapi: default alt", "entry", e.ID, "err", err)
			out = append(out, miss)
			continue
		}
		if !fc && !bc {
			continue // filled meanwhile
		}
		n, err := c.def.Impl.Update(ctx, e.ID, module.SaveInput{
			SiteID: c.site.ID, Locale: e.Locale, Slug: e.Slug, Fields: fields, Blocks: blocks, Version: e.Version, By: c.user.ID,
		})
		switch {
		case errors.Is(err, module.ErrConflict) || errors.As(err, new(module.ConflictError)):
			miss.Reason = "changed"
			out = append(out, miss)
		case err != nil:
			slog.ErrorContext(ctx, "adminapi: default alt", "entry", e.ID, "err", err)
			out = append(out, miss)
		default:
			c.emit(events.ContentSaved, n)
		}
	}
	return out
}
