package adminapi

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
	"openholm.com/core/formschema"
	"openholm.com/core/media"
	"openholm.com/core/menus"
	"openholm.com/core/module"
	"openholm.com/core/site"
)

// Audit finding kinds.
const (
	AuditKindSEO                 = module.KindSEO
	AuditKindMissingAlt          = "missing_alt"
	AuditKindDeletedFile         = "deleted_file"
	AuditKindBrokenLink          = module.KindBrokenLink
	AuditKindOutdatedTranslation = "outdated_translation"
	AuditKindSchema              = "schema"
	AuditKindTheme               = "theme"
	AuditKindWarning             = "warning"
)

// Audit severities.
const (
	AuditSeverityIssue   = "issue"
	AuditSeverityWarning = "warning"
)

const (
	auditDefaultLimit = 50
	auditMaxLimit     = 200
)

type siteAuditIn struct {
	Site   int64  `path:"site"`
	Scope  string `query:"scope" enum:"draft,live,both" doc:"Which copy of each entry to audit: draft (default), live (published copies only), or both (draft plus live when they differ)"`
	Type   string `query:"type" maxLength:"100" doc:"Only audit this content type (e.g. pages.page); omits menu checks"`
	Locale string `query:"locale" maxLength:"20" doc:"Only audit this language of the site; must be within your language limit"`
	Kind   string `query:"kind" enum:"seo,missing_alt,deleted_file,broken_link,outdated_translation,schema,theme,warning" doc:"Only return findings of this kind; summary always counts all kinds"`
	Offset int    `query:"offset" minimum:"0" doc:"Skip this many matching findings"`
	Limit  int    `query:"limit" minimum:"0" maximum:"200" doc:"Findings per page; 0 is 50"`
}

// AuditFinding is one problem found by a site audit on an entry or menu item.
type AuditFinding struct {
	Kind     string `json:"kind" enum:"seo,missing_alt,deleted_file,broken_link,outdated_translation,schema,theme,warning"`
	Severity string `json:"severity" enum:"issue,warning" doc:"issue blocks publishing; warning is advice"`
	// Entry fields (empty for menu findings).
	Type    string `json:"type,omitempty" doc:"Content type id (e.g. pages.page)"`
	DocID   string `json:"docId,omitempty" doc:"Document id shared by all languages of the entry"`
	EntryID string `json:"entryId,omitempty" doc:"Entry id (one language)"`
	Slug    string `json:"slug,omitempty"`
	Status  string `json:"status,omitempty" doc:"draft or published"`
	Copy    string `json:"copy,omitempty" doc:"Which copy of the entry has the finding: draft or live"`
	// Menu fields (set for menu findings).
	Slot   string `json:"slot,omitempty" doc:"Menu slot (e.g. header)"`
	ItemID int64  `json:"itemId,omitempty" doc:"Menu item id"`
	// Common fields.
	Locale  string `json:"locale" doc:"Language code"`
	Title   string `json:"title" doc:"Entry title or menu item label"`
	Pointer string `json:"pointer,omitempty" doc:"JSON pointer into the entry (e.g. /fields/seo/title, /blocks/0/data/image/alt)"`
	Where   string `json:"where,omitempty" doc:"Human block location (e.g. Gallery (block 4)); empty outside blocks"`
	Message string `json:"message"`
}

// AuditSummary counts findings across the whole audit before kind filtering and pagination.
type AuditSummary struct {
	Issues                int            `json:"issues" doc:"Findings that block publishing"`
	Warnings              int            `json:"warnings" doc:"Advice and non-blocking findings"`
	ByKind                map[string]int `json:"byKind" doc:"Total findings per kind"`
	EntriesChecked        int            `json:"entriesChecked" doc:"Entries inspected"`
	RestrictedCollections int            `json:"restrictedCollections,omitempty" doc:"Enabled collections skipped because the caller may not view them"`
}

// SiteAuditOut is one page of a site audit.
type SiteAuditOut struct {
	Scope   string         `json:"scope" enum:"draft,live,both"`
	Locales []string       `json:"locales" nullable:"false" doc:"Languages audited, in site order"`
	Summary AuditSummary   `json:"summary"`
	Total   int            `json:"total" doc:"Findings matching the filters (before offset and limit)"`
	Offset  int            `json:"offset"`
	Limit   int            `json:"limit"`
	HasMore bool           `json:"hasMore" doc:"More findings follow at offset + len(items)"`
	Items   []AuditFinding `json:"items" nullable:"false"`
}

type siteAuditResp struct{ Body SiteAuditOut }

func registerAuditOps(api huma.API, d Deps) {
	Register(api, Access{SiteMember: true, Token: TokenAllowed}, huma.Operation{
		OperationID: "site-audit", Method: http.MethodGet, Path: "/sites/{site}/audit", Tags: []string{"sites"},
		Summary: "Read-only audit of a site: SEO warnings, missing alt text, deleted files, broken internal links, schema and theme issues, and outdated translations",
	}, func(ctx context.Context, in *siteAuditIn) (*siteAuditResp, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		out, err := d.siteAudit(ctx, u, st, in)
		if err != nil {
			return nil, err
		}
		return &siteAuditResp{Body: out}, nil
	})
}

type docKey struct{ typ, doc string }

type docState struct {
	exists     bool
	liveLocale map[string]bool
}

type auditDocIndex struct {
	enabledTypes map[string]bool
	docs         map[docKey]*docState
}

func (idx *auditDocIndex) record(typ string, r module.Entry) {
	if r.ID == "" || r.Status == "missing" {
		return
	}
	k := docKey{typ, r.DocID}
	st := idx.docs[k]
	if st == nil {
		st = &docState{liveLocale: map[string]bool{}}
		idx.docs[k] = st
	}
	st.exists = true
	if r.Status == "published" {
		st.liveLocale[r.Locale] = true
	}
	for _, l := range r.Languages {
		if l.Status == "published" {
			st.liveLocale[l.Locale] = true
		}
	}
}

// auditLocales resolves the languages to audit, enforcing the member's SiteLocales limit.
func (d Deps) auditLocales(ctx context.Context, u auth.User, s site.Site, want string) ([]string, error) {
	if want != "" && !s.HasLocale(want) {
		return nil, problem(http.StatusNotFound, "not_found", "no such language on this site")
	}
	var allowed []string
	if !u.IsOwner {
		var err error
		allowed, err = d.Auth.SiteLocales(ctx, u.ID, s.ID)
		if err != nil {
			return nil, fail(ctx, "site locales", err)
		}
	}
	if len(allowed) > 0 {
		if want != "" {
			if !slices.Contains(allowed, want) {
				return nil, Error(http.StatusForbidden, "locale_scope",
					"You can only access "+strings.Join(allowed, ", ")+" on this site.")
			}
			return []string{want}, nil
		}
		out := make([]string, 0, len(allowed))
		for _, l := range s.Locales {
			if slices.Contains(allowed, l.Code) {
				out = append(out, l.Code)
			}
		}
		return out, nil
	}
	if want != "" {
		return []string{want}, nil
	}
	out := make([]string, len(s.Locales))
	for i, l := range s.Locales {
		out[i] = l.Code
	}
	return out, nil
}

func (d Deps) siteAudit(ctx context.Context, u auth.User, s site.Site, in *siteAuditIn) (SiteAuditOut, error) {
	scope := cmp.Or(in.Scope, "draft")
	limit := in.Limit
	if limit <= 0 {
		limit = auditDefaultLimit
	} else if limit > auditMaxLimit {
		limit = auditMaxLimit
	}

	locales, err := d.auditLocales(ctx, u, s, in.Locale)
	if err != nil {
		return SiteAuditOut{}, err
	}

	// Validate explicit type filter early, matching entries-list access rules.
	if in.Type != "" {
		cc, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return SiteAuditOut{}, err
		}
		if err := cc.needView(); err != nil {
			return SiteAuditOut{}, err
		}
	}

	// Collect all enabled collections in deterministic type order and build the site-wide document index.
	allDefs := slices.Clone(d.collections())
	slices.SortFunc(allDefs, func(a, b module.CollectionDef) int { return cmp.Compare(a.Type, b.Type) })

	idx := &auditDocIndex{
		enabledTypes: map[string]bool{},
		docs:         map[docKey]*docState{},
	}
	var enabled []module.CollectionDef
	listed := map[string]map[string][]module.Entry{} // type -> locale -> list rows

	for _, def := range allDefs {
		on, err := d.moduleOn(ctx, s.ID, OwnedCollection, def.Type)
		if err != nil {
			return SiteAuditOut{}, fail(ctx, "module switch", err)
		}
		if !on {
			continue
		}
		idx.enabledTypes[def.Type] = true
		enabled = append(enabled, def)
		byLoc := map[string][]module.Entry{}
		for _, l := range s.Locales {
			rows, err := def.Impl.List(ctx, s.ID, l.Code)
			if err != nil {
				return SiteAuditOut{}, fail(ctx, "audit list", err)
			}
			byLoc[l.Code] = rows
			for _, r := range rows {
				idx.record(def.Type, r)
			}
		}
		listed[def.Type] = byLoc
	}

	summary := AuditSummary{ByKind: map[string]int{}}
	var all []AuditFinding
	addFinding := func(f AuditFinding) {
		summary.ByKind[f.Kind]++
		if f.Severity == AuditSeverityIssue {
			summary.Issues++
		} else {
			summary.Warnings++
		}
		all = append(all, f)
	}

	for _, def := range enabled {
		if in.Type != "" && def.Type != in.Type {
			continue
		}
		c := collCall{ctx: ctx, d: d, def: def, user: u, site: s}
		if !c.canView() {
			summary.RestrictedCollections++
			continue
		}
		refSpecs := extractRefFields(def.Fields)
		offered := BlockSchemas(def, s.Themes())
		byLoc := listed[def.Type]

		for _, loc := range locales {
			for _, r := range byLoc[loc] {
				if r.ID == "" || r.Status == "missing" || (r.Locale != "" && r.Locale != loc) {
					continue
				}
				e, err := def.Impl.Get(ctx, s.ID, r.ID)
				if errors.Is(err, module.ErrEntryNotFound) {
					continue // deleted concurrently
				}
				if err != nil {
					return SiteAuditOut{}, fail(ctx, "audit entry", err)
				}
				if e.Locale != "" && e.Locale != loc {
					continue
				}
				if scope == "live" && e.Live == nil {
					continue
				}
				summary.EntriesChecked++

				if scope == "draft" || scope == "both" {
					if err := c.auditCopy(idx, refSpecs, offered, e, "draft", e.Slug, entryTitle(def, e),
						e.Fields, e.Blocks, e.Issues, e.Warnings, addFinding); err != nil {
						return SiteAuditOut{}, err
					}
				}
				if (scope == "live" && e.Live != nil) || (scope == "both" && liveDiffers(e)) {
					liveIssues, liveWarnings := e.Issues, e.Warnings
					if liveDiffers(e) {
						liveIssues, liveWarnings = nil, nil
						if lc, ok := def.Impl.(module.LiveChecker); ok {
							var liveOK bool
							liveIssues, liveWarnings, liveOK, err = lc.CheckLive(ctx, s.ID, e.ID)
							if errors.Is(err, module.ErrEntryNotFound) {
								continue
							}
							if err != nil {
								return SiteAuditOut{}, fail(ctx, "audit live entry", err)
							}
							if !liveOK {
								continue
							}
						}
					}
					liveTitle := cmp.Or(titleOf(e.Live.Fields, cmp.Or(def.TitleField, "title")), entryTitle(def, e))
					if err := c.auditCopy(idx, refSpecs, offered, e, "live", e.Live.Slug, liveTitle,
						e.Live.Fields, e.Live.Blocks, liveIssues, liveWarnings, addFinding); err != nil {
						return SiteAuditOut{}, err
					}
				}
				if e.Outdated {
					copyName := "draft"
					if scope == "live" {
						copyName = "live"
					}
					msg := fmt.Sprintf("Translation is behind %s (source published since it was created)", e.SourceLocale)
					if e.SourceVersion > 0 {
						msg = fmt.Sprintf("Translation is behind %s (source updated since version %d)", e.SourceLocale, e.SourceVersion)
					}
					addFinding(AuditFinding{
						Kind:     AuditKindOutdatedTranslation,
						Severity: AuditSeverityWarning,
						Type:     def.Type,
						DocID:    e.DocID,
						EntryID:  e.ID,
						Slug:     e.Slug,
						Status:   e.Status,
						Copy:     copyName,
						Locale:   e.Locale,
						Title:    entryTitle(def, e),
						Message:  msg,
					})
				}
			}
		}
	}

	// Audit declared menu slots for broken page links when no single content type filter is set.
	if in.Type == "" && d.Menus != nil {
		if err := d.auditMenus(ctx, s, locales, idx, addFinding); err != nil {
			return SiteAuditOut{}, err
		}
	}

	// Filter by kind after computing site-wide summary.
	matching := all
	if in.Kind != "" {
		matching = make([]AuditFinding, 0)
		for _, f := range all {
			if f.Kind == in.Kind {
				matching = append(matching, f)
			}
		}
	}

	total := len(matching)
	items := []AuditFinding{}
	if in.Offset < total {
		end := min(in.Offset+limit, total)
		items = matching[in.Offset:end]
	}

	return SiteAuditOut{
		Scope:   scope,
		Locales: locales,
		Summary: summary,
		Total:   total,
		Offset:  in.Offset,
		Limit:   limit,
		HasMore: in.Offset+len(items) < total,
		Items:   items,
	}, nil
}

// liveDiffers reports whether an entry is published and its live copy differs from its draft.
func liveDiffers(e module.Entry) bool {
	if e.Live == nil {
		return false
	}
	return e.Changed || e.Slug != e.Live.Slug || !bytes.Equal(e.Fields, e.Live.Fields) || !bytes.Equal(e.Blocks, e.Live.Blocks)
}

func (c collCall) auditCopy(
	idx *auditDocIndex,
	refSpecs []refFieldSpec,
	offered map[string]module.BlockSchema,
	e module.Entry,
	copyName, slug, title string,
	fields, blocks json.RawMessage,
	issues, warnings []module.FieldError,
	add func(AuditFinding),
) error {
	where := c.whereIn(module.Entry{Blocks: blocks})
	base := func(kind, severity, pointer, msg string) {
		add(AuditFinding{
			Kind:     kind,
			Severity: severity,
			Type:     c.def.Type,
			DocID:    e.DocID,
			EntryID:  e.ID,
			Slug:     slug,
			Status:   e.Status,
			Copy:     copyName,
			Locale:   e.Locale,
			Title:    title,
			Pointer:  pointer,
			Where:    where(pointer),
			Message:  msg,
		})
	}

	for _, f := range issues {
		base(AuditKindSchema, AuditSeverityIssue, f.Pointer, f.Message)
	}

	if c.d.Media != nil {
		mediaIssues, err := c.d.Media.Issues(c.ctx, c.site.ID, e.Locale, c.issueRefs(fields, blocks))
		if err != nil {
			return fail(c.ctx, "audit media issues", err)
		}
		for _, f := range mediaIssues {
			kind := AuditKindMissingAlt
			if f.Message == media.MsgFileDeleted {
				kind = AuditKindDeletedFile
			}
			base(kind, AuditSeverityIssue, f.Pointer, f.Message)
		}
	}

	for _, w := range warnings {
		kind := w.Kind
		if kind == "" {
			if w.Advice {
				kind = AuditKindWarning
			} else {
				kind = AuditKindTheme
			}
		}
		base(kind, AuditSeverityWarning, w.Pointer, w.Message)
	}

	c.auditRefFields(idx, refSpecs, e.Locale, fields, func(ptr, msg string) {
		base(AuditKindBrokenLink, AuditSeverityWarning, ptr, msg)
	})
	c.auditBlockDocRefs(idx, offered, e.Locale, blocks, func(ptr, msg string) {
		base(AuditKindBrokenLink, AuditSeverityWarning, ptr, msg)
	})
	return nil
}

// refFieldSpec describes one top-level schema property marked "x-openholm-widget": "ref".
type refFieldSpec struct {
	name  string
	types []string
}

// extractRefFields returns the top-level reference fields of a collection schema, sorted by name.
func extractRefFields(schema json.RawMessage) []refFieldSpec {
	if len(schema) == 0 {
		return nil
	}
	var s struct {
		Properties map[string]struct {
			Widget string `json:"x-openholm-widget"`
			Ref    struct {
				Types []string `json:"types"`
			} `json:"x-openholm-ref"`
		} `json:"properties"`
	}
	if json.Unmarshal(schema, &s) != nil {
		return nil
	}
	var out []refFieldSpec
	for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
		p := s.Properties[name]
		if p.Widget == "ref" && len(p.Ref.Types) > 0 {
			out = append(out, refFieldSpec{name: name, types: p.Ref.Types})
		}
	}
	return out
}

func (c collCall) auditRefFields(idx *auditDocIndex, specs []refFieldSpec, locale string, fields json.RawMessage, emit func(ptr, msg string)) {
	if len(specs) == 0 || len(fields) == 0 {
		return
	}
	var vals map[string]any
	if json.Unmarshal(fields, &vals) != nil || vals == nil {
		return
	}
	hidden := formschema.HiddenIn(c.def.Fields, fields)
	check := func(ptr string, types []string, docID string) {
		if docID == "" {
			return
		}
		if msg := c.checkRefTarget(idx, types, docID, locale); msg != "" {
			emit(ptr, msg)
		}
	}
	for _, sp := range specs {
		rel := "/" + escapeAuditPointer(sp.name)
		if hidden(rel) {
			continue
		}
		v, ok := vals[sp.name]
		if !ok || v == nil {
			continue
		}
		ptr := "/fields" + rel
		switch x := v.(type) {
		case string:
			check(ptr, sp.types, x)
		case []any:
			for i, item := range x {
				if id, ok := item.(string); ok {
					check(ptr+"/"+strconv.Itoa(i), sp.types, id)
				}
			}
		}
	}
}

func (c collCall) checkRefTarget(idx *auditDocIndex, types []string, docID, locale string) string {
	var anyEnabled, anyExists bool
	for _, typ := range types {
		if idx.enabledTypes[typ] {
			anyEnabled = true
		}
		if ds := idx.docs[docKey{typ, docID}]; ds != nil && ds.exists {
			anyExists = true
			if ds.liveLocale[locale] || ds.liveLocale[c.site.DefaultLocale] {
				return ""
			}
		}
		if c.d.Pages != nil {
			if _, _, ok := c.d.Pages(c.ctx, c.site.ID, typ, docID, locale); ok {
				return ""
			}
			if locale != c.site.DefaultLocale {
				if _, _, ok := c.d.Pages(c.ctx, c.site.ID, typ, docID, c.site.DefaultLocale); ok {
					return ""
				}
			}
		}
	}
	if !anyEnabled && len(types) == 1 {
		return fmt.Sprintf("Broken reference: content type %q is not available on this site", types[0])
	}
	if !anyExists {
		return "Broken reference: target document not found"
	}
	return "Referenced document is not published"
}

func (c collCall) auditBlockDocRefs(idx *auditDocIndex, offered map[string]module.BlockSchema, locale string, blocksJSON json.RawMessage, emit func(ptr, msg string)) {
	if len(blocksJSON) == 0 {
		return
	}
	var items []struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(blocksJSON, &items) != nil {
		return
	}
	for i, b := range items {
		bs, on := offered[b.Type]
		if !on || len(b.Data) == 0 {
			continue
		}
		var data any
		if json.Unmarshal(b.Data, &data) != nil {
			continue
		}
		hidden := formschema.HiddenIn(bs.Schema, b.Data)
		base := "/blocks/" + strconv.Itoa(i) + "/data"
		walkDocRefs(data, "", func(relPtr, typ, doc string) {
			if hidden(relPtr) {
				return
			}
			if msg := c.checkDocRefTarget(idx, typ, doc, locale); msg != "" {
				emit(base+relPtr, msg)
			}
		})
	}
}

func (c collCall) checkDocRefTarget(idx *auditDocIndex, typ, doc, locale string) string {
	if typ == "" || doc == "" {
		return ""
	}
	ds := idx.docs[docKey{typ, doc}]
	if ds != nil && ds.exists && (ds.liveLocale[locale] || ds.liveLocale[c.site.DefaultLocale]) {
		return ""
	}
	if c.d.Pages != nil {
		if _, _, ok := c.d.Pages(c.ctx, c.site.ID, typ, doc, locale); ok {
			return ""
		}
		if locale != c.site.DefaultLocale {
			if _, _, ok := c.d.Pages(c.ctx, c.site.ID, typ, doc, c.site.DefaultLocale); ok {
				return ""
			}
		}
	}
	if ds != nil && ds.exists {
		return "Internal link target is not published"
	}
	if !idx.enabledTypes[typ] {
		return fmt.Sprintf("Broken internal link: content type %q is not available on this site", typ)
	}
	return "Broken internal link: target document not found"
}

// walkDocRefs traverses decoded block data in deterministic key order and calls fn for every span docref.
func walkDocRefs(v any, relPtr string, fn func(relPtr, typ, doc string)) {
	switch t := v.(type) {
	case map[string]any:
		if _, hasText := t["text"].(string); hasText {
			if ref, ok := t["docref"].(map[string]any); ok {
				typ, _ := ref["type"].(string)
				doc, _ := ref["doc"].(string)
				fn(relPtr+"/docref", typ, doc)
			}
		}
		for _, k := range slices.Sorted(maps.Keys(t)) {
			if k == "docref" {
				continue
			}
			walkDocRefs(t[k], relPtr+"/"+escapeAuditPointer(k), fn)
		}
	case []any:
		for i, item := range t {
			walkDocRefs(item, relPtr+"/"+strconv.Itoa(i), fn)
		}
	}
}

func (d Deps) auditMenus(ctx context.Context, s site.Site, locales []string, idx *auditDocIndex, add func(AuditFinding)) error {
	for _, slot := range d.menuSlots(s) {
		items, _, err := d.Menus.ItemsVersion(ctx, s.ID, slot.Slot)
		if err != nil {
			return fail(ctx, "audit menus", err)
		}
		for _, it := range items {
			if it.Hidden || it.Kind != menus.KindPage {
				continue
			}
			for _, loc := range locales {
				if msg := d.checkMenuPageTarget(ctx, s, idx, it.Type, it.Doc, loc); msg != "" {
					title := cmp.Or(it.Labels[loc], it.Labels[s.DefaultLocale], fmt.Sprintf("Menu item #%d", it.ID))
					add(AuditFinding{
						Kind:     AuditKindBrokenLink,
						Severity: AuditSeverityWarning,
						Slot:     slot.Slot,
						ItemID:   it.ID,
						Locale:   loc,
						Title:    title,
						Message:  msg,
					})
				}
			}
		}
	}
	return nil
}

func (d Deps) checkMenuPageTarget(ctx context.Context, s site.Site, idx *auditDocIndex, typ, doc, loc string) string {
	ds := idx.docs[docKey{typ, doc}]
	if ds != nil && ds.exists && ds.liveLocale[loc] {
		return ""
	}
	if d.Pages != nil {
		if _, _, ok := d.Pages(ctx, s.ID, typ, doc, loc); ok {
			return ""
		}
	}
	if ds != nil && ds.exists {
		return "Menu item target is not published in " + loc
	}
	if !idx.enabledTypes[typ] {
		return fmt.Sprintf("Menu item links to unavailable content type %q", typ)
	}
	return "Menu item links to a missing or deleted document"
}

func escapeAuditPointer(s string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(s)
}
