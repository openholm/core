package adminapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"

	"openholm.com/core/formschema"
	"openholm.com/core/media"
	"openholm.com/core/module"
)

// msgForeignFile refuses a media value naming another site's file.
const msgForeignFile = "not a file of this site"

// BlockSchemas are def's block types on any of themes: the module blocks and those of every theme listed (type
// names are unique in a build).
func BlockSchemas(def module.CollectionDef, themes []string) map[string]module.BlockSchema {
	out := map[string]module.BlockSchema{}
	if def.Blocks == nil {
		return out
	}
	for _, th := range themes {
		maps.Copy(out, def.Blocks(th))
	}
	return out
}

// EntryRefs finds the files an entry of def uses, by the schema marks of its fields and of its block types on any
// of themes. Pass every compiled theme: a block of a theme the site no longer uses keeps its files' uses exact (alt,
// dark versions), as the reference index and the media checks need.
func EntryRefs(def module.CollectionDef, themes []string, fields, blocks json.RawMessage) []media.Ref {
	m := BlockSchemas(def, themes)
	bs := make(map[string]json.RawMessage, len(m))
	for typ, b := range m {
		bs[typ] = b.Schema
	}
	return media.Refs(def.Fields, bs, fields, blocks)
}

// themeIDs are the compiled themes' ids; current alone without Deps.Themes.
func (d Deps) themeIDs(current string) []string {
	if d.Themes == nil {
		return []string{current}
	}
	var out []string
	for _, m := range d.Themes() {
		out = append(out, m.ID)
	}
	if !slices.Contains(out, current) {
		out = append(out, current)
	}
	return out
}

// refs is EntryRefs over every compiled theme.
func (c collCall) refs(fields, blocks json.RawMessage) []media.Ref {
	return EntryRefs(c.def, c.d.themeIDs(c.site.Theme), fields, blocks)
}

// issueRefs is refs with the uses the editor cannot edit marked Loose, so they raise no publish issue: those inside a
// block the site's theme does not offer (the site does not render it) and those in a field its condition hides.
func (c collCall) issueRefs(fields, blocks json.RawMessage) []media.Ref {
	refs := c.refs(fields, blocks)
	hidden := formschema.HiddenIn(c.def.Fields, fields)
	for i, r := range refs {
		if p, ok := strings.CutPrefix(r.Path, "/fields"); ok && hidden(p) {
			refs[i].Loose = true
		}
	}
	var items []struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(blocks, &items) != nil {
		return refs
	}
	var offered map[string]module.BlockSchema
	if c.def.Blocks != nil {
		offered = c.def.Blocks(c.site.Theme)
	}
	hiddenAt := map[int]func(string) bool{} // by block, made at its first file
	for i, r := range refs {
		rest, ok := strings.CutPrefix(r.Path, "/blocks/")
		if !ok {
			continue
		}
		index, inBlock, _ := strings.Cut(rest, "/")
		n, err := strconv.Atoi(index)
		if err != nil || n < 0 || n >= len(items) {
			continue
		}
		b, on := offered[items[n].Type]
		if !on {
			refs[i].Loose = true
			continue
		}
		if hiddenAt[n] == nil {
			hiddenAt[n] = formschema.HiddenIn(b.Schema, items[n].Data)
		}
		if p, ok := strings.CutPrefix(inBlock, "data"); ok && hiddenAt[n](p) {
			refs[i].Loose = true
		}
	}
	return refs
}

// withMediaIssues adds to e's issues those of its files: missing alt text, deleted files.
func (c collCall) withMediaIssues(e module.Entry) (module.Entry, error) {
	if c.d.Media == nil {
		return e, nil
	}
	found, err := c.d.Media.Issues(c.ctx, c.site.ID, e.Locale, c.issueRefs(e.Fields, e.Blocks))
	if err != nil || len(found) == 0 {
		return e, err
	}
	issues := make([]module.FieldError, len(e.Issues), len(e.Issues)+len(found))
	copy(issues, e.Issues)
	for _, f := range found {
		issues = append(issues, module.FieldError{Pointer: f.Pointer, Message: f.Message})
	}
	e.Issues = issues
	return e, nil
}

// refuseForeign answers 422 when fields or blocks name a file of another site: a structural error, not stored.
func (c collCall) refuseForeign(fields, blocks json.RawMessage) error {
	if c.d.Media == nil {
		return nil
	}
	return foreignErr(c.d.Media.Foreign(c.ctx, c.site.ID, c.refs(fields, blocks)))
}

// foreignErr turns the foreign refs of a value into the answer: none is nil, else a 422 with an error at each id.
func foreignErr(refs []media.Ref, err error) error {
	if err != nil {
		return err
	}
	if len(refs) == 0 {
		return nil
	}
	ve := module.ValidationError{}
	for _, r := range refs {
		ve.Errors = append(ve.Errors, module.FieldError{Pointer: r.Path + "/id", Message: msgForeignFile})
	}
	return ve
}

// fillTranslationAlts gives the files of a new translation e the alt of its language: the copy keeps the files
// with empty alt, then each file's default alt in that language fills it. The change is a draft write through the
// collection; a version conflict (someone changed the entry first) skips it, and so does a failure, logged: the
// translation stands either way.
func (c collCall) fillTranslationAlts(e module.Entry) module.Entry {
	if c.d.Media == nil {
		return e
	}
	var uses []media.Ref
	var pids []string
	for _, r := range c.refs(e.Fields, e.Blocks) {
		if !r.Dark && !r.Link && !r.Loose {
			uses = append(uses, r)
			pids = append(pids, r.PID)
		}
	}
	if len(uses) == 0 {
		return e
	}
	defaults, err := c.d.Media.DefaultAltsIn(c.ctx, c.site.ID, e.Locale, pids)
	if err != nil {
		slog.ErrorContext(c.ctx, "adminapi: translation alt", "entry", e.ID, "err", err)
		return e
	}
	alts := make(map[string]string, len(uses))
	for _, r := range uses {
		alts[r.Path] = defaults[r.PID] // "" when the file has none in this language
	}
	fields, fc, ferr := media.WithAlts(e.Fields, "/fields", alts)
	blocks, bc, berr := media.WithAlts(e.Blocks, "/blocks", alts)
	if err := errors.Join(ferr, berr); err != nil {
		slog.ErrorContext(c.ctx, "adminapi: translation alt", "entry", e.ID, "err", err)
		return e
	}
	if !fc && !bc {
		return e
	}
	n, err := c.def.Impl.Update(c.ctx, e.ID, module.SaveInput{
		SiteID: c.site.ID, Locale: e.Locale, Slug: e.Slug, Fields: fields, Blocks: blocks, Version: e.Version, By: c.user.ID,
	})
	switch {
	case errors.Is(err, module.ErrConflict):
		return e
	case err != nil:
		slog.ErrorContext(c.ctx, "adminapi: translation alt", "entry", e.ID, "err", err)
		return e
	}
	return n
}

// fillNewAlts gives each new use of a file that has no alt the file's default alt in locale (a default alt fills
// new uses). A use is new when the draft before (prevFields, prevBlocks; none for a new entry) had no use
// of the same file at the same place, so an alt an editor cleared on purpose stays cleared. The admin picker fills
// the alt itself; this is for the callers that do not (tokens, MCP agents). A failure is logged and the input saved
// as sent: the save stands either way, with its missing-alt issues.
func (c collCall) fillNewAlts(locale string, fields, blocks, prevFields, prevBlocks json.RawMessage) (json.RawMessage, json.RawMessage) {
	if c.d.Media == nil {
		return fields, blocks
	}
	type place struct{ path, pid string }
	had := map[place]bool{}
	if prevFields != nil || prevBlocks != nil {
		for _, r := range c.refs(prevFields, prevBlocks) {
			had[place{r.Path, r.PID}] = true
		}
	}
	var uses []media.Ref
	var pids []string
	for _, r := range c.issueRefs(fields, blocks) {
		if r.Dark || r.Link || r.Loose || strings.TrimSpace(r.Alt) != "" || had[place{r.Path, r.PID}] {
			continue
		}
		uses = append(uses, r)
		pids = append(pids, r.PID)
	}
	if len(uses) == 0 {
		return fields, blocks
	}
	defaults, err := c.d.Media.DefaultAltsIn(c.ctx, c.site.ID, locale, pids)
	if err != nil {
		slog.ErrorContext(c.ctx, "adminapi: default alt on save", "err", err)
		return fields, blocks
	}
	alts := make(map[string]string, len(uses))
	for _, r := range uses {
		if alt := defaults[r.PID]; alt != "" {
			alts[r.Path] = alt
		}
	}
	nf, _, ferr := media.FillAlts(fields, "/fields", alts)
	nb, _, berr := media.FillAlts(blocks, "/blocks", alts)
	if err := errors.Join(ferr, berr); err != nil {
		slog.ErrorContext(c.ctx, "adminapi: default alt on save", "err", err)
		return fields, blocks
	}
	return nf, nb
}

// refusePublish answers 422 when the draft cur, at the version the client sent, has issues of its files; the
// collection checks its own issues when it publishes. Another version is left to the collection's conflict.
func (c collCall) refusePublish(cur module.Entry, version string) error {
	if cur.Version != version {
		return nil
	}
	n := len(cur.Issues)
	e, err := c.withMediaIssues(cur)
	if err != nil {
		return fail(c.ctx, "media issues", err)
	}
	if len(e.Issues) == n {
		return nil
	}
	return c.entryErr(module.ValidationError{Errors: e.Issues})
}
