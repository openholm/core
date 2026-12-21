package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/events"
	"openholm.com/core/module"
)

// copyPrefix starts the title of a copy in every language ("Copy of Головна").
const copyPrefix = "Copy of "

// maxSlugTries bounds the search for a free address of a copy: "-copy", "-copy-2", … "-copy-50".
const maxSlugTries = 50

// registerDuplicateOps serves Duplicate of a document: a new draft document with the fields and blocks of every
// language of the source, "Copy of …" titles and free addresses, never live.
func registerDuplicateOps(api huma.API, d Deps, base string, acc Access, tags []string) {
	Register(api, acc, huma.Operation{
		OperationID: "entries-duplicate", Method: http.MethodPost, Path: base + "/{id}/duplicate", Tags: tags,
		Summary: "Copy the entry's document in every language it has, as a new draft document (\"Copy of …\", free addresses); " +
			"needs the create permission and every language of the document within the caller's languages. " +
			"Answers the copy in the entry's language",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *entryPath) (*entryResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.needView(); err != nil {
			return nil, err
		}
		if err := c.need(c.def.Perms.Create); err != nil {
			return nil, err
		}
		e, err := c.duplicate(in.ID)
		if err != nil {
			return nil, err
		}
		return c.one(e)
	})
}

// duplicate copies the document of entry id and returns the copy in that entry's language.
func (c collCall) duplicate(id string) (module.Entry, error) {
	src, err := c.def.Impl.Get(c.ctx, c.site.ID, id)
	if err != nil {
		return module.Entry{}, c.entryErr(err)
	}
	// The languages the document has, in the site's order; an entry without the list stands alone.
	var ids []string
	for _, l := range src.Languages {
		if l.ID != "" {
			ids = append(ids, l.ID)
		}
	}
	if len(ids) == 0 {
		ids = []string{src.ID}
	}
	var def module.Entry
	others := make([]module.Entry, 0, len(ids))
	for _, lid := range ids {
		e := src
		if lid != src.ID {
			if e, err = c.def.Impl.Get(c.ctx, c.site.ID, lid); err != nil {
				return module.Entry{}, c.entryErr(err)
			}
		}
		// Every language is written: one outside the caller's limit refuses the whole copy.
		if err := c.needLocale(e.Locale); err != nil {
			return module.Entry{}, err
		}
		if e.Locale == c.site.DefaultLocale {
			def = e
		} else {
			others = append(others, e)
		}
	}
	// A document starts in the default language (Collection.Create); without it there is nothing to start from.
	if def.ID == "" {
		return module.Entry{}, problem(http.StatusUnprocessableEntity, "no_default_language",
			fmt.Sprintf("This document has no %s version to copy from", c.site.DefaultLocale))
	}

	first, err := c.freeSlug(def.Slug, func(slug string) (module.Entry, error) {
		return c.def.Impl.Create(c.ctx, module.SaveInput{SiteID: c.site.ID, Locale: def.Locale, Slug: slug,
			Fields: c.copyTitle(def.Fields), Blocks: def.Blocks, By: c.user.ID})
	})
	if err != nil {
		return module.Entry{}, c.entryErr(err)
	}
	made := []module.Entry{first}
	// The translations are added to the copy, so they point to the copy's own default language. The copy is never
	// live, so none of them is Outdated, whatever the source's were. Shared fields stay on the default row.
	for _, o := range others {
		tr, err := c.def.Impl.Translate(c.ctx, c.site.ID, first.ID, o.Locale, "empty", c.user.ID)
		if err == nil {
			tr, err = c.freeSlug(o.Slug, func(slug string) (module.Entry, error) {
				return c.def.Impl.Update(c.ctx, tr.ID, module.SaveInput{SiteID: c.site.ID, Locale: o.Locale, Slug: slug,
					Fields: c.copyTitle(o.Fields), Blocks: o.Blocks, Version: tr.Version, By: c.user.ID})
			})
		}
		if err != nil {
			c.dropCopy(first.ID)
			return module.Entry{}, c.entryErr(err)
		}
		made = append(made, tr)
	}
	out := first
	for _, e := range made {
		c.emit(events.ContentSaved, e)
		if e.Locale == src.Locale {
			out = e
		}
	}
	return out, nil
}

// freeSlug runs write with "<slug>-copy", then "-copy-2", … while the address is taken.
func (c collCall) freeSlug(slug string, write func(string) (module.Entry, error)) (module.Entry, error) {
	var err error
	for n := 1; n <= maxSlugTries; n++ {
		try := slug + "-copy"
		if n > 1 {
			try = fmt.Sprintf("%s-copy-%d", slug, n)
		}
		var e module.Entry
		if e, err = write(try); err == nil || !slugTaken(err) {
			return e, err
		}
	}
	return module.Entry{}, err
}

// slugTaken reports a refusal of the address alone.
func slugTaken(err error) bool {
	var vv module.ValidationError
	var vp *module.ValidationError
	switch {
	case errors.As(err, &vp):
		vv = *vp
	case errors.As(err, &vv):
	default:
		return false
	}
	return len(vv.Errors) == 1 && vv.Errors[0].Pointer == "/slug"
}

// copyTitle puts "Copy of " in front of the title field; fields without a text title are copied as they are.
func (c collCall) copyTitle(fields json.RawMessage) json.RawMessage {
	key := c.def.TitleField
	var m map[string]json.RawMessage
	if key == "" || json.Unmarshal(fields, &m) != nil {
		return fields
	}
	var title string
	if json.Unmarshal(m[key], &title) != nil {
		return fields
	}
	raw, err := json.Marshal(copyPrefix + title)
	if err != nil {
		return fields
	}
	m[key] = raw
	out, err := json.Marshal(m)
	if err != nil {
		return fields
	}
	return out
}

// dropCopy erases a copy that failed half way: its document goes to the trash and out of it for good. A failure here
// is logged; the half copy then stays as a draft the person can delete.
func (c collCall) dropCopy(id string) {
	// Not cancelled with the request: a browser that gave up (the tab closed) must not leave the half copy behind.
	ctx := context.WithoutCancel(c.ctx)
	e, err := c.def.Impl.Get(ctx, c.site.ID, id)
	if err == nil {
		var trashID string
		if trashID, _, err = c.def.Impl.DeleteDocument(ctx, c.site.ID, e.ID, e.Version, c.user.ID); err == nil {
			_, err = c.def.Impl.PurgeTrash(ctx, c.site.ID, trashID)
		}
	}
	if err != nil {
		_ = fail(c.ctx, "drop a failed copy", err)
	}
}
