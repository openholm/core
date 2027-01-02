package adminapi

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/auth"
	"openholm.com/core/events"
	"openholm.com/core/module"
	"openholm.com/core/schedule"
	"openholm.com/core/site"
)

// EntryOut is an entry of an editable collection. Fields and blocks are opaque JSON the
// collection validates; list rows carry the fields and leave the blocks out.
//
// Slug, fields and blocks are the working draft; live is the published copy the site serves.
type EntryOut struct {
	ID        string          `json:"id"`
	DocID     string          `json:"docId" doc:"Shared by the locales of one document"`
	Locale    string          `json:"locale"`
	Slug      string          `json:"slug"`
	Address   string          `json:"address" doc:"The entry's public path by its draft slug, with the language prefix the site uses (\"/uk/blog/hello\", \"/\" for the home page); empty when the type gives none and for a missing row"`
	Status    string          `json:"status" enum:"draft,published,missing" doc:"missing: a list row of a document with no entry in this language (id is empty)"`
	Title     string          `json:"title"`
	Fields    json.RawMessage `json:"fields,omitempty" doc:"Any JSON; its schema is the collection's, see the manifest"`
	Blocks    json.RawMessage `json:"blocks,omitempty" doc:"Any JSON; a list of {id, type, data, anchor?, themes?}. themes holds texts for one theme: theme id -> field -> text; leave it out to keep them, send {} to remove them"`
	Live      *LiveOut        `json:"live" doc:"The published copy; null when the entry is not live"`
	Changed   bool            `json:"changed" doc:"Live, and the draft differs from the live copy"`
	Issues    []IssueOut      `json:"issues" doc:"Problems of the draft: its schema's, and its files' (missing alt text, a deleted file); publishing is refused while there are any. Empty in lists"`
	Warnings  []IssueOut      `json:"warnings" nullable:"false" doc:"What the publish checklist shows without stopping publishing (a block of a theme the site no longer uses, a missing meta description). Empty in lists"`
	CreatedBy *int64          `json:"createdBy"`
	UpdatedBy *int64          `json:"updatedBy"`
	// The people's display names; empty when the id is null or the account is gone.
	CreatedByName      string  `json:"createdByName"`
	UpdatedByName      string  `json:"updatedByName"`
	UpdatedByToken     *int64  `json:"updatedByToken" doc:"Personal access token behind the last draft write; null for a signed-in user"`
	UpdatedByTokenName string  `json:"updatedByTokenName" doc:"Empty when the id is null; a revoked token keeps its name"`
	CreatedAt          string  `json:"createdAt" doc:"UTC, 2006-01-02T15:04:05Z"`
	UpdatedAt          string  `json:"updatedAt" doc:"UTC, 2006-01-02T15:04:05Z"`
	PublishedAt        *string `json:"publishedAt" doc:"First publication"`
	// LastPublishedAt and PublishedVersion describe the newest publication; the version is 0 when not live.
	LastPublishedAt  *string `json:"lastPublishedAt"`
	PublishedVersion int     `json:"publishedVersion"`
	Version          string  `json:"version" doc:"Opaque; send it back with the next change, a mismatch answers 409"`
	// Translations.
	SourceLocale  string    `json:"sourceLocale" doc:"The language this entry was translated from; empty for the original"`
	SourceVersion int       `json:"sourceVersion" doc:"Version of the source this translation matches; 0 when none"`
	Outdated      bool      `json:"outdated" doc:"The source is live with a newer version than sourceVersion"`
	Languages     []LangOut `json:"languages" doc:"The document in every language of the site, in the site's order"`
	// Scheduled publishing.
	Schedule *ScheduleOut `json:"schedule" doc:"What is scheduled on the entry; null when nothing is"`
}

// LangOut is one language of an entry's document.
type LangOut struct {
	Locale   string `json:"locale"`
	ID       string `json:"id" doc:"Empty when missing"`
	Status   string `json:"status" enum:"draft,published,missing"`
	Changed  bool   `json:"changed"`
	Outdated bool   `json:"outdated"`
}

// LiveOut is the published copy of an entry. Blocks is left out of list rows.
type LiveOut struct {
	Slug   string          `json:"slug"`
	Fields json.RawMessage `json:"fields,omitempty" doc:"Any JSON"`
	Blocks json.RawMessage `json:"blocks,omitempty" doc:"Any JSON"`
}

// IssueOut is a problem of a draft, shaped like the errors of a 422.
type IssueOut struct {
	Pointer string `json:"pointer" doc:"JSON pointer into the entry, e.g. /fields/title or /blocks/2/data/title"`
	Message string `json:"message"`
	Where   string `json:"where,omitempty" doc:"Where a problem in a block is, as the editor names it: \"Gallery (block 4)\"; empty for the fields"`
}

// blockAt matches a pointer into a block: its index.
var blockAt = regexp.MustCompile(`^/blocks/([0-9]+)(/|$)`)

// whereIn names where pointer points in e, as the editor does (admin content/UnshownErrors whereOf): "<block label>
// (block N)" for a block, by the label of its type on the site's themes, another compiled theme's or the type itself;
// "" for anything else.
func (c collCall) whereIn(e module.Entry) func(pointer string) string {
	var blocks []struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(e.Blocks, &blocks) // stored blocks are a JSON array; anything else names no block
	var labels map[string]module.BlockSchema
	return func(pointer string) string {
		m := blockAt.FindStringSubmatch(pointer)
		if m == nil {
			return ""
		}
		i, err := strconv.Atoi(m[1])
		if err != nil || i >= len(blocks) {
			return ""
		}
		typ := blocks[i].Type
		if labels == nil {
			labels = BlockSchemas(c.def, c.site.Themes())
		}
		label := labels[typ].Label
		if label == "" {
			if other, ok := c.d.unavailableIn(c.def, c.site.Theme)[typ]; ok {
				label = other.Label
			}
		}
		return fmt.Sprintf("%s (block %d)", cmp.Or(label, typ, "Block"), i+1)
	}
}

// issuesOut is fs of e as the API answers them, each named where it is.
func (c collCall) issuesOut(e module.Entry, fs []module.FieldError) []IssueOut {
	where := c.whereIn(e)
	out := make([]IssueOut, len(fs))
	for i, f := range fs {
		out[i] = IssueOut{Pointer: f.Pointer, Message: f.Message, Where: where(f.Pointer)}
	}
	return out
}

type entryResp struct{ Body EntryOut }
type entriesResp struct{ Body []EntryOut }

type entryPath struct {
	Site int64  `path:"site"`
	Type string `path:"type"`
	ID   string `path:"id"`
}

type listEntriesIn struct {
	Site   int64  `path:"site"`
	Type   string `path:"type"`
	Locale string `query:"locale" doc:"Defaults to the site's default locale"`
	Q      string `query:"q" maxLength:"200" doc:"Only rows whose title or slug contains this text, ignoring case"`
}

type createEntryIn struct {
	Site   int64  `path:"site"`
	Type   string `path:"type"`
	Locale string `query:"locale" doc:"Defaults to the site's default locale"`
	Body   struct {
		Slug   string          `json:"slug"`
		Fields json.RawMessage `json:"fields,omitempty" doc:"Any JSON"`
		Blocks json.RawMessage `json:"blocks,omitempty" doc:"Any JSON"`
	}
}

type updateEntryIn struct {
	Site int64  `path:"site"`
	Type string `path:"type"`
	ID   string `path:"id"`
	Body struct {
		Slug    string          `json:"slug"`
		Fields  json.RawMessage `json:"fields,omitempty" doc:"Any JSON"`
		Blocks  json.RawMessage `json:"blocks,omitempty" doc:"Any JSON"`
		Version string          `json:"version" maxLength:"100"`
	}
}

type upToDateIn struct {
	Site int64  `path:"site"`
	Type string `path:"type"`
	ID   string `path:"id"`
	Body struct {
		Version       string `json:"version" maxLength:"100"`
		SourceVersion int    `json:"sourceVersion" minimum:"1" doc:"The source's version the translation was reviewed against; 409 source_changed when its live version is another"`
	}
}

type entryStatusIn struct {
	Site int64  `path:"site"`
	Type string `path:"type"`
	ID   string `path:"id"`
	Body struct {
		Version string `json:"version" maxLength:"100"`
	}
}

type publishEntryIn struct {
	Site int64  `path:"site"`
	Type string `path:"type"`
	ID   string `path:"id"`
	Body struct {
		Version string `json:"version" maxLength:"100"`
		Note    string `json:"note,omitempty" doc:"What changed, at most 200 characters; kept with the version"`
	}
}

type translateEntryIn struct {
	Site int64  `path:"site"`
	Type string `path:"type"`
	ID   string `path:"id" doc:"The entry to translate from"`
	Body struct {
		Locale string `json:"locale" minLength:"1" maxLength:"20"`
		Mode   string `json:"mode" enum:"copy,empty" doc:"copy: from the entry's live copy (its draft when never published); empty: start empty"`
	}
}

type deleteEntryIn struct {
	Site    int64  `path:"site"`
	Type    string `path:"type"`
	ID      string `path:"id"`
	Version string `query:"version" required:"true" maxLength:"100"`
	All     bool   `query:"all" doc:"Move every language of the entry's document to the trash at once"`
}

// TrashedOut is the answer of a delete: the trash row the entries went to, the handle of their restore (Undo).
type TrashedOut struct {
	TrashID string `json:"trashId"`
}

type trashedResp struct{ Body TrashedOut }

// matching keeps the rows whose title or slug contains q, ignoring case; all of them for an empty q.
func matching(rows []EntryOut, q string) []EntryOut {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return rows
	}
	out := []EntryOut{}
	for _, r := range rows {
		if strings.Contains(strings.ToLower(r.Title), q) || strings.Contains(strings.ToLower(r.Slug), q) {
			out = append(out, r)
		}
	}
	return out
}

var errForbidden = func() error { return problem(http.StatusForbidden, "forbidden", "not allowed") }

// titleOf reads a string field of an entry's fields; "" when absent or not a string.
func titleOf(fields json.RawMessage, key string) string {
	if key == "" || len(fields) == 0 {
		return ""
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(fields, &m) != nil {
		return ""
	}
	var s string
	if json.Unmarshal(m[key], &s) != nil {
		return ""
	}
	return s
}

func toEntryOut(def module.CollectionDef, e module.Entry, names, tokenNames map[int64]string) EntryOut {
	title := entryTitle(def, e)
	ts := func(t time.Time) string { return t.UTC().Format(timeLayout) }
	name := func(id *int64) string {
		if id == nil {
			return ""
		}
		return names[*id]
	}
	var live *LiveOut
	if e.Live != nil {
		live = &LiveOut{Slug: e.Live.Slug, Fields: e.Live.Fields, Blocks: e.Live.Blocks}
	}
	// Named where they are by collCall.out, which knows the site's theme.
	issues := make([]IssueOut, len(e.Issues))
	for i, f := range e.Issues {
		issues[i] = IssueOut{Pointer: f.Pointer, Message: f.Message}
	}
	warnings := make([]IssueOut, len(e.Warnings))
	for i, f := range e.Warnings {
		warnings[i] = IssueOut{Pointer: f.Pointer, Message: f.Message}
	}
	langs := make([]LangOut, len(e.Languages))
	for i, l := range e.Languages {
		langs[i] = LangOut{Locale: l.Locale, ID: l.ID, Status: l.Status, Changed: l.Changed, Outdated: l.Outdated}
	}
	tokenName := ""
	if e.UpdatedByToken != nil {
		tokenName = tokenNames[*e.UpdatedByToken]
	}
	return EntryOut{
		CreatedByName: name(e.CreatedBy), UpdatedByName: name(e.UpdatedBy),
		UpdatedByToken: e.UpdatedByToken, UpdatedByTokenName: tokenName,
		ID: e.ID, DocID: e.DocID, Locale: e.Locale, Slug: e.Slug, Status: e.Status, Title: title,
		Fields: e.Fields, Blocks: e.Blocks, Live: live, Changed: e.Changed, Issues: issues, Warnings: warnings,
		CreatedBy: e.CreatedBy, UpdatedBy: e.UpdatedBy,
		CreatedAt: ts(e.CreatedAt), UpdatedAt: ts(e.UpdatedAt), PublishedAt: stamp(e.PublishedAt),
		LastPublishedAt: stamp(e.LastPublishedAt), PublishedVersion: e.PublishedVersion, Version: e.Version,
		SourceLocale: e.SourceLocale, SourceVersion: e.SourceVersion, Outdated: e.Outdated, Languages: langs,
	}
}

// conflictInfo carries who and when changed an entry into a 409 answer.
type conflictInfo struct{ name, at string }

func (c conflictInfo) Error() string { return "conflict by " + c.name }

// entryErr maps what a collection returns to an answer. A stale version names the person
// who wrote the entry last and when, for the editor's banner.
func (c collCall) entryErr(err error) error {
	var vp *module.ValidationError
	var vv module.ValidationError
	var ce module.ConflictError
	var iu module.InUseError
	var iup *module.InUseError
	switch {
	case errors.As(err, &iup) && iup != nil:
		return problem(http.StatusConflict, "in_use", "the document is used", pagesInfo(c.docUseOuts(iup.Uses)))
	case errors.As(err, &iu):
		return problem(http.StatusConflict, "in_use", "the document is used", pagesInfo(c.docUseOuts(iu.Uses)))
	case errors.Is(err, module.ErrEntryNotFound):
		return problem(http.StatusNotFound, "not_found", "no such entry")
	case errors.Is(err, module.ErrNotPublished):
		return problem(http.StatusUnprocessableEntity, "not_published", "the entry is not published")
	case errors.Is(err, module.ErrSourceChanged):
		return problem(http.StatusConflict, "source_changed", "the source was published again since it was reviewed")
	case errors.As(err, &ce):
		info := conflictInfo{at: ce.UpdatedAt.UTC().Format(timeLayout)}
		if ce.UpdatedBy != nil {
			// A failed lookup only leaves the name out of the answer.
			if names, nerr := c.d.Auth.UserNames(c.ctx, []int64{*ce.UpdatedBy}); nerr == nil {
				info.name = names[*ce.UpdatedBy]
			}
		}
		return problem(http.StatusConflict, "conflict", "someone else changed this entry", info)
	case errors.Is(err, module.ErrConflict):
		return problem(http.StatusConflict, "conflict", "someone else changed this entry")
	case errors.As(err, &vp):
		vv = *vp
	case errors.As(err, &vv):
	default:
		return fail(c.ctx, "collection", err)
	}
	errs := make([]error, len(vv.Errors))
	for i, f := range vv.Errors {
		errs[i] = fieldErr(f.Pointer, f.Message)
	}
	return problem(http.StatusUnprocessableEntity, "invalid_entry", "the entry is not valid", errs...)
}

// DocUseOut is an entry that uses a document (409 in_use on an entry delete).
type DocUseOut struct {
	Type   string `json:"type"`
	Doc    string `json:"doc" doc:"The document id of the entry"`
	ID     string `json:"id" doc:"The entry id (one language)"`
	Locale string `json:"locale"`
	Title  string `json:"title"`
	Draft  bool   `json:"draft" doc:"Its draft uses the document"`
	Live   bool   `json:"live" doc:"Its live copy uses the document"`
	// Restricted: the caller may not open entries of the type; doc, id and title are left out.
	Restricted bool `json:"restricted,omitempty" doc:"The caller may not open entries of this type: doc, id and title are empty"`
}

// docUseOuts are the uses as the caller may see them: an entry of a type the caller cannot open (or no such type)
// keeps only its type, language and draft/live marks.
func (c collCall) docUseOuts(us []module.DocUse) []DocUseOut {
	view := map[string]bool{}
	out := make([]DocUseOut, len(us))
	for i, u := range us {
		ok, seen := view[u.Type]
		if !seen {
			if cc, err := newCollCall(c.ctx, c.d, u.Type); err == nil {
				ok = cc.canView()
			}
			view[u.Type] = ok
		}
		if !ok {
			out[i] = DocUseOut{Type: u.Type, Locale: u.Locale, Draft: u.Draft, Live: u.Live, Restricted: true}
			continue
		}
		out[i] = DocUseOut{Type: u.Type, Doc: u.Doc, ID: u.Entry, Locale: u.Locale, Title: u.Title, Draft: u.Draft, Live: u.Live}
	}
	return out
}

// DocUses are uses as the caller of the API call in ctx may see them, for a module operation that lists the entries
// using a document: an entry of a type the caller cannot open keeps only its type, language and draft/live marks.
// Outside an API call every use is restricted.
func DocUses(ctx context.Context, us []module.DocUse) []DocUseOut {
	r := reqFrom(ctx)
	if r.deps == nil {
		out := make([]DocUseOut, len(us))
		for i, u := range us {
			out[i] = DocUseOut{Type: u.Type, Locale: u.Locale, Draft: u.Draft, Live: u.Live, Restricted: true}
		}
		return out
	}
	return collCall{ctx: ctx, d: *r.deps}.docUseOuts(us)
}

// pagesInfo puts the uses of an InUseError, as the caller may see them, into a problem's pages.
type pagesInfo []DocUseOut

func (p pagesInfo) Error() string { return "the document is used" }

// collCall is what every collection operation resolves first: the type, the caller and
// the site, plus a permission check against the type's declaration.
type collCall struct {
	ctx  context.Context
	d    Deps
	def  module.CollectionDef
	user auth.User
	site site.Site
	// scope keeps the caller's language limit once read (nil: read on every ask).
	scope *localeScope
}

// localeScope is the languages a member is limited to on the site, read once per call.
type localeScope struct {
	once    sync.Once
	locales []string
	err     error
}

func newCollCall(ctx context.Context, d Deps, typ string) (collCall, error) {
	u, _ := UserFrom(ctx)
	st, _ := SiteFrom(ctx)
	for _, def := range d.collections() {
		if def.Type != typ {
			continue
		}
		// The collection of a module that is off on the site is not there.
		if on, err := d.moduleOn(ctx, st.ID, OwnedCollection, typ); err != nil {
			return collCall{}, fail(ctx, "module switch", err)
		} else if !on {
			return collCall{}, moduleOff()
		}
		return collCall{ctx: ctx, d: d, def: def, user: u, site: st, scope: &localeScope{}}, nil
	}
	return collCall{}, problem(http.StatusNotFound, "not_found", "no such collection")
}

// out renders entries with the names of the people and tokens behind them and their schedules, one query each.
func (c collCall) out(entries ...module.Entry) ([]EntryOut, error) {
	seen, seenTok := map[int64]bool{}, map[int64]bool{}
	var ids, tokenIDs []int64
	for _, e := range entries {
		for _, id := range []*int64{e.CreatedBy, e.UpdatedBy} {
			if id != nil && !seen[*id] {
				seen[*id] = true
				ids = append(ids, *id)
			}
		}
		if id := e.UpdatedByToken; id != nil && !seenTok[*id] {
			seenTok[*id] = true
			tokenIDs = append(tokenIDs, *id)
		}
	}
	names, err := c.d.Auth.UserNames(c.ctx, ids)
	if err != nil {
		return nil, fail(c.ctx, "user names", err)
	}
	tokenNames, err := c.d.Auth.AccessTokenNames(c.ctx, tokenIDs)
	if err != nil {
		return nil, fail(c.ctx, "token names", err)
	}
	scheds, err := c.schedulesOf(entries)
	if err != nil {
		return nil, fail(c.ctx, "schedules", err)
	}
	addrs := c.addresses(entries)
	out := make([]EntryOut, len(entries))
	for i, e := range entries {
		out[i] = toEntryOut(c.def, e, names, tokenNames)
		if len(e.Issues)+len(e.Warnings) > 0 {
			out[i].Issues, out[i].Warnings = c.issuesOut(e, e.Issues), c.issuesOut(e, e.Warnings)
		}
		out[i].Address = addrs[i]
		out[i].Schedule = scheduleOf(scheds[e.ID])
	}
	return out, nil
}

// addresses are the public paths of entries with their language prefixes, in order: what the type's Addresser gives,
// "" for an entry without one (a missing row) and for every entry of a type without an Addresser.
func (c collCall) addresses(entries []module.Entry) []string {
	out := make([]string, len(entries))
	a, ok := c.def.Impl.(module.Addresser)
	if !ok || len(entries) == 0 {
		return out
	}
	paths := a.Addresses(c.ctx, c.site.ID, entries)
	for i, e := range entries {
		if i < len(paths) && paths[i] != "" && e.ID != "" {
			out[i] = site.PublicURL(c.site, e.Locale, paths[i], false)
		}
	}
	return out
}

// addressBase is the path a new entry of the type starts with ("/blog/"), "" when its entries have no address.
func addressBase(def module.CollectionDef) string {
	if a, ok := def.Impl.(module.Addresser); ok {
		return a.AddressBase()
	}
	return ""
}

// one is out for a single entry, shaped as an answer, with the issues of its files.
func (c collCall) one(e module.Entry) (*entryResp, error) {
	e, err := c.withMediaIssues(e)
	if err != nil {
		return nil, fail(c.ctx, "media issues", err)
	}
	o, err := c.out(e)
	if err != nil {
		return nil, err
	}
	return &entryResp{Body: o[0]}, nil
}

func (c collCall) can(perm string) (bool, error) {
	ok, err := userCan(c.ctx, c.d, c.user, c.site.ID, perm)
	if err != nil {
		return false, fail(c.ctx, "can", err)
	}
	return ok, nil
}

// need refuses unless the user holds perm.
func (c collCall) need(perm string) error {
	ok, err := c.can(perm)
	if err != nil {
		return err
	}
	if !ok {
		return errForbidden()
	}
	return nil
}

// needView refuses unless the user may edit some entries of the type.
func (c collCall) needView() error {
	for _, p := range []string{c.def.Perms.Edit, c.def.Perms.EditOwn} {
		ok, err := c.can(p)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}
	return errForbidden()
}

// needPublishIfLive asks for the publish permission when e is live: changing or deleting
// a published entry changes the public site.
func (c collCall) needPublishIfLive(e module.Entry) error {
	if e.Status != "published" {
		return nil
	}
	return c.need(c.def.Perms.Publish)
}

// needEdit refuses unless the user may change the draft of e: pages.edit, or pages.edit.own
// on their own entry. A live entry needs no more: the draft is not the public site.
func (c collCall) needEdit(e module.Entry) error {
	ok, err := c.can(c.def.Perms.Edit)
	if err != nil {
		return err
	}
	if !ok && e.CreatedBy != nil && *e.CreatedBy == c.user.ID {
		if ok, err = c.can(c.def.Perms.EditOwn); err != nil {
			return err
		}
	}
	if !ok {
		return errForbidden()
	}
	return nil
}

// needLocale refuses (403 locale_scope) a write in a language outside the caller's limit on the site: the owner and a
// member with no limit may write any language. A limit that cannot be read is a 500, never "all languages".
func (c collCall) needLocale(locale string) error {
	if c.user.IsOwner {
		return nil
	}
	s := c.scope
	if s == nil {
		s = &localeScope{}
	}
	s.once.Do(func() { s.locales, s.err = c.d.Auth.SiteLocales(c.ctx, c.user.ID, c.site.ID) })
	if s.err != nil {
		return fail(c.ctx, "site locales", s.err)
	}
	if len(s.locales) == 0 || slices.Contains(s.locales, locale) {
		return nil
	}
	return Error(http.StatusForbidden, "locale_scope", "You can only change "+strings.Join(s.locales, ", ")+" on this site.")
}

// deleteDocument moves every language of cur's document to the trash, cur at version, and returns the trash id: a live
// language needs the publish permission, and a document holding the default language's fixed entry (the home page)
// cannot go.
func (c collCall) deleteDocument(cur module.Entry, version string) (string, error) {
	entries, err := c.documentOf(cur)
	if err != nil {
		return "", err
	}
	if err := c.mayDeleteDocument(cur, entries); err != nil {
		return "", err
	}
	trashID, gone, err := c.def.Impl.DeleteDocument(c.ctx, c.site.ID, cur.ID, version, c.user.ID)
	if err != nil {
		return "", c.entryErr(err)
	}
	for _, e := range gone {
		c.emit(events.ContentTrashed, e)
	}
	return trashID, nil
}

// documentOf reads every language of cur's document as it is now, cur first: cur's snapshot of the others is not
// trusted. A language gone meanwhile is left out.
func (c collCall) documentOf(cur module.Entry) ([]module.Entry, error) {
	entries := []module.Entry{cur}
	for _, l := range cur.Languages {
		if l.ID == "" || l.ID == cur.ID {
			continue
		}
		e, err := c.def.Impl.Get(c.ctx, c.site.ID, l.ID)
		if errors.Is(err, module.ErrEntryNotFound) {
			continue // gone meanwhile
		}
		if err != nil {
			return nil, c.entryErr(err)
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// mayDeleteDocument refuses when the document of cur, its languages as documentOf reads them, cannot go to the trash:
// it holds the default language's fixed entry or cur is fixed (409 fixed), or a language is live and the person
// lacks the publish permission (403), or a language is outside the person's languages (403 locale_scope).
func (c collCall) mayDeleteDocument(cur module.Entry, entries []module.Entry) error {
	for _, e := range entries {
		if err := c.needLocale(e.Locale); err != nil {
			return err
		}
		if c.fixed(e.Slug) && (e.Locale == c.site.DefaultLocale || e.ID == cur.ID) {
			return problem(http.StatusConflict, "fixed", "this entry cannot be deleted")
		}
		if err := c.needPublishIfLive(e); err != nil {
			return err
		}
	}
	return nil
}

// publishOne makes cur's draft live, cur at version, the way entries-publish does once the person may publish: refused
// (422) while its files have issues, announced, and a pending or failed scheduled publish dropped (done by hand, it
// is moot).
func (c collCall) publishOne(cur module.Entry, version, note string) (module.Entry, error) {
	if err := c.refusePublish(cur, version); err != nil {
		return module.Entry{}, err
	}
	e, err := c.def.Impl.Publish(c.ctx, c.site.ID, cur.ID, version, note, c.user.ID)
	if err != nil {
		return module.Entry{}, c.entryErr(err)
	}
	c.emit(events.ContentPublished, e)
	c.dropSchedule(e, schedule.ActionPublish)
	return e, nil
}

// unpublishOne takes the entry id, at version, off the site the way entries-unpublish does once the person may
// publish: announced, and a pending or failed scheduled unpublish dropped.
func (c collCall) unpublishOne(id, version string) (module.Entry, error) {
	e, err := c.def.Impl.Unpublish(c.ctx, c.site.ID, id, version, c.user.ID)
	if err != nil {
		return module.Entry{}, c.entryErr(err)
	}
	c.emit(events.ContentUnpublished, e)
	c.dropSchedule(e, schedule.ActionUnpublish)
	return e, nil
}

func (c collCall) fixed(slug string) bool { return slices.Contains(c.def.FixedSlugs, slug) }

func (c collCall) locale(q string) string {
	if q != "" {
		return q
	}
	return c.site.DefaultLocale
}

// prefill adds to the posted fields of a new entry each key the type's Prefill gives and the request lacks: a posted
// key, null included, wins. Fields that are not a JSON object are left to the collection to refuse.
func (c collCall) prefill(ctx context.Context, posted json.RawMessage) (json.RawMessage, error) {
	if c.def.Prefill == nil {
		return posted, nil
	}
	start := c.def.Prefill(ctx, c.site.ID, c.user.ID)
	if len(start) == 0 {
		return posted, nil
	}
	have := map[string]json.RawMessage{}
	if t := bytes.TrimSpace(posted); len(t) > 0 && !bytes.Equal(t, []byte("null")) {
		if err := json.Unmarshal(posted, &have); err != nil {
			return posted, nil
		}
	}
	for k, v := range start {
		if _, ok := have[k]; ok {
			continue
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("prefill %q: %w", k, err)
		}
		have[k] = raw
	}
	return json.Marshal(have)
}

func registerCollectionOps(api huma.API, d Deps) {
	const base = "/sites/{site}/collections/{type}/entries"
	acc := Access{SiteMember: true}
	draft := Access{SiteMember: true, Token: TokenAllowed}   // reads and drafts, also with a token
	publish := Access{SiteMember: true, Token: TokenPublish} // with a token only when it may publish
	tags := []string{"collections"}

	Register(api, draft, huma.Operation{
		OperationID: "entries-list", Method: http.MethodGet, Path: base, Tags: tags,
		Summary: "One row per document in a locale, with its fields (no blocks); a document not in that language is a row with status missing and an empty id",
	}, func(ctx context.Context, in *listEntriesIn) (*entriesResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.needView(); err != nil {
			return nil, err
		}
		entries, err := c.def.Impl.List(ctx, c.site.ID, c.locale(in.Locale))
		if err != nil {
			return nil, c.entryErr(err)
		}
		rows, err := c.out(entries...)
		if err != nil {
			return nil, err
		}
		return &entriesResp{Body: matching(rows, in.Q)}, nil
	})

	Register(api, draft, huma.Operation{
		OperationID: "entries-get", Method: http.MethodGet, Path: base + "/{id}", Tags: tags,
		Summary: "One entry with its fields and blocks",
	}, func(ctx context.Context, in *entryPath) (*entryResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.needView(); err != nil {
			return nil, err
		}
		e, err := c.def.Impl.Get(ctx, c.site.ID, in.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		return c.one(e)
	})

	Register(api, draft, huma.Operation{
		OperationID: "entries-create", Method: http.MethodPost, Path: base, Tags: tags,
		Summary: "Create a draft entry", DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *createEntryIn) (*entryResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.need(c.def.Perms.Create); err != nil {
			return nil, err
		}
		if err := c.refuseForeign(in.Body.Fields, in.Body.Blocks); err != nil {
			return nil, c.entryErr(err)
		}
		locale := c.locale(in.Locale)
		if err := c.needLocale(locale); err != nil {
			return nil, err
		}
		posted, err := c.prefill(ctx, in.Body.Fields)
		if err != nil {
			return nil, fail(ctx, "prefill", err)
		}
		fields, blocks := c.fillNewAlts(locale, posted, in.Body.Blocks, nil, nil)
		e, err := c.def.Impl.Create(ctx, module.SaveInput{
			SiteID: c.site.ID, Locale: locale, Slug: in.Body.Slug,
			Fields: fields, Blocks: blocks, By: c.user.ID,
		})
		if err != nil {
			return nil, c.entryErr(err)
		}
		c.emit(events.ContentSaved, e)
		return c.one(e)
	})

	Register(api, draft, huma.Operation{
		OperationID: "entries-update", Method: http.MethodPut, Path: base + "/{id}", Tags: tags,
		Summary: "Replace the draft: slug, fields and blocks. A live entry stays as it is until published",
	}, func(ctx context.Context, in *updateEntryIn) (*entryResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.needView(); err != nil {
			return nil, err
		}
		cur, err := c.def.Impl.Get(ctx, c.site.ID, in.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		if err := c.needEdit(cur); err != nil {
			return nil, err
		}
		if err := c.needLocale(cur.Locale); err != nil {
			return nil, err
		}
		if c.fixed(cur.Slug) && in.Body.Slug != cur.Slug {
			return nil, problem(http.StatusUnprocessableEntity, "fixed_slug", "this address cannot be changed",
				fieldErr("/slug", "this address cannot be changed"))
		}
		if err := c.refuseForeign(in.Body.Fields, in.Body.Blocks); err != nil {
			return nil, c.entryErr(err)
		}
		fields, blocks := c.fillNewAlts(cur.Locale, in.Body.Fields, in.Body.Blocks, cur.Fields, cur.Blocks)
		e, err := c.def.Impl.Update(ctx, in.ID, module.SaveInput{
			SiteID: c.site.ID, Locale: cur.Locale, Slug: in.Body.Slug,
			Fields: fields, Blocks: blocks, Version: in.Body.Version, By: c.user.ID,
		})
		if err != nil {
			return nil, c.entryErr(err)
		}
		c.emit(events.ContentSaved, e)
		return c.one(e)
	})

	Register(api, publish, huma.Operation{
		OperationID: "entries-publish", Method: http.MethodPost, Path: base + "/{id}/publish", Tags: tags,
		Summary: "Make the draft live, as a new version; refused (422) while the draft has issues, its files' included",
	}, func(ctx context.Context, in *publishEntryIn) (*entryResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.need(c.def.Perms.Publish); err != nil {
			return nil, err
		}
		cur, err := c.def.Impl.Get(ctx, c.site.ID, in.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		if err := c.needLocale(cur.Locale); err != nil {
			return nil, err
		}
		e, err := c.publishOne(cur, in.Body.Version, in.Body.Note)
		if err != nil {
			return nil, err
		}
		return c.one(e)
	})

	Register(api, publish, huma.Operation{
		OperationID: "entries-unpublish", Method: http.MethodPost, Path: base + "/{id}/unpublish", Tags: tags,
		Summary: "Take the entry off the site; the draft and the versions stay",
	}, func(ctx context.Context, in *entryStatusIn) (*entryResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.need(c.def.Perms.Publish); err != nil {
			return nil, err
		}
		cur, err := c.def.Impl.Get(ctx, c.site.ID, in.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		if err := c.needLocale(cur.Locale); err != nil {
			return nil, err
		}
		e, err := c.unpublishOne(in.ID, in.Body.Version)
		if err != nil {
			return nil, err
		}
		return c.one(e)
	})

	Register(api, draft, huma.Operation{
		OperationID: "entries-translate", Method: http.MethodPost, Path: base + "/{id}/translations", Tags: tags,
		Summary: "Add the entry's document in another language of the site, as a draft; needs the create permission and the right to read entries. " +
			"A copy keeps the files, each with its default alt text in the new language (empty when it has none)",
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *translateEntryIn) (*entryResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		// A copy reads the source: Create alone does not grant reading entries.
		if err := c.needView(); err != nil {
			return nil, err
		}
		if err := c.need(c.def.Perms.Create); err != nil {
			return nil, err
		}
		// The copy is written in the target language; the source is only read.
		if err := c.needLocale(in.Body.Locale); err != nil {
			return nil, err
		}
		src, err := c.def.Impl.Get(ctx, c.site.ID, in.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		e, err := c.def.Impl.Translate(ctx, c.site.ID, src.ID, in.Body.Locale, in.Body.Mode, c.user.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		e = c.fillTranslationAlts(e)
		c.emit(events.ContentSaved, e)
		return c.one(e)
	})

	registerDuplicateOps(api, d, base, draft, tags)

	Register(api, draft, huma.Operation{
		OperationID: "entries-up-to-date", Method: http.MethodPost, Path: base + "/{id}/up-to-date", Tags: tags,
		Summary: "Record that a translation matches its source's live version; makes no version. " +
			"409 source_changed when that version is not the sourceVersion reviewed",
	}, func(ctx context.Context, in *upToDateIn) (*entryResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.needView(); err != nil {
			return nil, err
		}
		cur, err := c.def.Impl.Get(ctx, c.site.ID, in.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		if err := c.needEdit(cur); err != nil {
			return nil, err
		}
		if err := c.needLocale(cur.Locale); err != nil {
			return nil, err
		}
		e, err := c.def.Impl.MarkUpToDate(ctx, c.site.ID, in.ID, in.Body.Version, in.Body.SourceVersion, c.user.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		c.emit(events.ContentSaved, e)
		return c.one(e)
	})

	registerHistoryOps(api, d, base)
	registerPreviewOps(api, d, base)
	registerReadyOps(api, d, base)

	Register(api, acc, huma.Operation{
		OperationID: "entries-delete", Method: http.MethodDelete, Path: base + "/{id}", Tags: tags,
		Summary: "Move one language entry to the trash (the languages translated from it lose their source), " +
			"or every language of its document at once; a live one also needs the publish permission. " +
			"The trash keeps it 30 days; it comes back as a draft",
	}, func(ctx context.Context, in *deleteEntryIn) (*trashedResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.need(c.def.Perms.Delete); err != nil {
			return nil, err
		}
		cur, err := c.def.Impl.Get(ctx, c.site.ID, in.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		if in.All {
			id, err := c.deleteDocument(cur, in.Version)
			if err != nil {
				return nil, err
			}
			return &trashedResp{Body: TrashedOut{TrashID: id}}, nil
		}
		if err := c.needLocale(cur.Locale); err != nil {
			return nil, err
		}
		if err := c.needPublishIfLive(cur); err != nil {
			return nil, err
		}
		// Each language has its own home, but only the default language's is fixed.
		if c.fixed(cur.Slug) && cur.Locale == c.site.DefaultLocale {
			return nil, problem(http.StatusConflict, "fixed", "this entry cannot be deleted")
		}
		id, err := c.def.Impl.Delete(ctx, c.site.ID, in.ID, in.Version, c.user.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		c.emit(events.ContentTrashed, cur)
		return &trashedResp{Body: TrashedOut{TrashID: id}}, nil
	})
}
