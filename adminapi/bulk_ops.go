package adminapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/module"
	"openholm.com/core/schedule"
)

// Bulk actions on the entries of a list: publish, unpublish, schedule or move to the trash
// many entries in one call. Each entry goes through the code of its single operation (its permission, conflicts,
// events and schedule drops) on its own: one refused never stops the others. check: true answers what a run would do
// and writes nothing, for the confirm sheets.

// bulkMax is how many items one bulk call takes.
const bulkMax = 200

// The reasons of a bulk item, short English text the admin shows as it is.
const (
	reasonChanged     = "changed meanwhile"
	reasonLive        = "already live"
	reasonNotLive     = "not live"
	reasonFixed       = "this page can't be deleted"
	reasonNeedPublish = "needs the publish permission"
	reasonLocale      = "outside your languages"
	reasonNeedDelete  = "needs the delete permission"
	reasonProblems    = "has problems"
	reasonNotFound    = "not found"
	reasonOrder       = "the unpublish must come after the publish"
	reasonNothing     = "nothing scheduled"
	reasonFailed      = "could not be done"
	reasonInUse       = "used on pages"
)

// BulkItemIn is an entry a bulk call names, at the version the list showed.
type BulkItemIn struct {
	ID      string `json:"id" minLength:"1" maxLength:"100"`
	Version string `json:"version" maxLength:"100"`
}

type bulkEntriesIn struct {
	Site int64  `path:"site"`
	Type string `path:"type"`
	Body struct {
		Action      string       `json:"action" enum:"publish,unpublish,schedule,trash"`
		Items       []BulkItemIn `json:"items" doc:"1 to 200 entries; more or none answers 422 at /items"`
		Languages   string       `json:"languages,omitempty" required:"false" enum:"this,all" default:"this" doc:"this: the entries named; all: every language of their documents too. Trash always moves whole documents"`
		PublishAt   optTime      `json:"publishAt,omitempty" required:"false" doc:"schedule: when the drafts go live, as entries-schedule takes it; null clears it"`
		UnpublishAt optTime      `json:"unpublishAt,omitempty" required:"false" doc:"schedule: when the entries leave the site; null clears it"`
		Check       bool         `json:"check,omitempty" required:"false" doc:"Answer what a run would do (ready, skipped, failed) and change nothing"`
	}
}

// BulkItemOut is what a bulk call did, or would do, to one entry.
type BulkItemOut struct {
	ID     string `json:"id"`
	DocID  string `json:"docId" doc:"Empty for an entry not found"`
	Locale string `json:"locale"`
	Title  string `json:"title"`
	Live   bool   `json:"live" doc:"The entry was live before the call"`
	// ready: a check found it can be done; done: a run did it; skipped: nothing to do; failed: refused, see reason.
	Outcome string     `json:"outcome" enum:"ready,done,skipped,failed"`
	Reason  string     `json:"reason" doc:"Why it was skipped or failed, as the admin shows it (\"changed meanwhile\", \"already live\"); empty when ready or done"`
	Issues  []IssueOut `json:"issues" nullable:"false" doc:"The draft's problems when the reason is \"has problems\""`
}

// BulkEntriesOut is the answer of a bulk call: one item per entry it acted on, in the order named (each followed by
// the other languages it took), and the trash ids of a trash run, one per document, for Undo.
type BulkEntriesOut struct {
	Items    []BulkItemOut `json:"items" nullable:"false"`
	TrashIDs []string      `json:"trashIds" nullable:"false"`
}

type bulkEntriesResp struct{ Body BulkEntriesOut }

// bulkCall is one bulk call: the collection call, what it asks, and whether the person holds the permission its
// action needs.
type bulkCall struct {
	collCall
	action, languages string
	check             bool
	may               bool
	pub, unpub        optTime
	// sent is the version each named entry was sent at; another language is taken at the version read.
	sent map[string]string
}

func registerBulkEntriesOps(api huma.API, d Deps) {
	// As publishing: with a token only when it may publish. A token never holds a delete permission, so its trash
	// items fail on their own (see may below).
	publish := Access{SiteMember: true, Token: TokenPublish}
	Register(api, publish, huma.Operation{
		OperationID: "entries-bulk", Method: http.MethodPost, Path: "/sites/{site}/collections/{type}/entries/bulk",
		Tags:    []string{"collections"},
		Summary: "Publish, unpublish, schedule or move to the trash many entries; check answers what would happen and changes nothing",
		Description: "Each entry is its own call of the single operation: its permission (publish, or delete for the trash), " +
			"its version (a stale one fails that entry, \"changed meanwhile\"), its events. One refused never stops the others. " +
			"Trash moves whole documents, every language, one trash id each.",
	}, func(ctx context.Context, in *bulkEntriesIn) (*bulkEntriesResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.needView(); err != nil {
			return nil, err
		}
		b := in.Body
		if n := len(b.Items); n < 1 || n > bulkMax {
			return nil, problem(http.StatusUnprocessableEntity, "invalid_items", "send 1 to 200 items",
				fieldErr("/items", "send 1 to 200 items"))
		}
		bc := bulkCall{collCall: c, action: b.Action, languages: b.Languages, check: b.Check, pub: b.PublishAt, unpub: b.UnpublishAt,
			sent: map[string]string{}}
		perm := c.def.Perms.Publish
		switch b.Action {
		case "trash":
			perm = c.def.Perms.Delete
		case "schedule":
			if err := d.needSchedules(ctx); err != nil {
				return nil, err
			}
			if !b.PublishAt.sent && !b.UnpublishAt.sent {
				return nil, problem(http.StatusUnprocessableEntity, "invalid_schedule", "the times cannot be scheduled",
					fieldErr("/publishAt", "set a publish or an unpublish time"))
			}
			if err := schedule.Validate(d.Now().UTC(), b.PublishAt.set(), b.UnpublishAt.set()); err != nil {
				return nil, invalidSchedule(ctx, err)
			}
		}
		if bc.may, err = c.can(perm); err != nil {
			return nil, err
		}
		// collCall.can asks the role alone; a token is narrowed to its class too, as Can does: the delete permission
		// is never a token's, so a token's trash items fail where entries-delete refuses the token outright.
		if t, ok := TokenFrom(ctx); ok && !tokenMay(t, perm) {
			bc.may = false
		}
		for _, it := range b.Items {
			if _, ok := bc.sent[it.ID]; !ok {
				bc.sent[it.ID] = it.Version
			}
		}
		return &bulkEntriesResp{Body: bc.run(b.Items)}, nil
	})
}

// run acts on the items in order. An item is read now and, with languages all (always for the trash), its
// document's other languages too; an entry or a document is acted on once, however often it is named. A failure
// fails the entries it touches and the run goes on: the answer names what each item came to.
func (bc bulkCall) run(items []BulkItemIn) BulkEntriesOut {
	out := BulkEntriesOut{Items: []BulkItemOut{}, TrashIDs: []string{}}
	seen, seenDoc := map[string]bool{}, map[string]bool{}
	whole := bc.languages == "all" || bc.action == "trash"
	for _, it := range items {
		if seen[it.ID] {
			continue
		}
		cur, err := bc.def.Impl.Get(bc.ctx, bc.site.ID, it.ID)
		if err != nil {
			seen[it.ID] = true
			item := BulkItemOut{ID: it.ID, Issues: []IssueOut{}}
			bc.refused(&item, bc.entryErr(err))
			out.Items = append(out.Items, item)
			continue
		}
		group := []module.Entry{cur}
		if whole {
			if group, err = bc.documentOf(cur); err != nil {
				seen[it.ID] = true
				item := bc.item(cur)
				bc.refused(&item, err)
				out.Items = append(out.Items, item)
				continue
			}
		}
		if bc.action == "trash" {
			doc := cur.DocID
			if doc == "" {
				doc = "entry:" + cur.ID
			}
			if seenDoc[doc] {
				continue
			}
			seenDoc[doc] = true
			for _, e := range group {
				seen[e.ID] = true
			}
			moved, trashID := bc.trash(cur, group)
			out.Items = append(out.Items, moved...)
			if trashID != "" {
				out.TrashIDs = append(out.TrashIDs, trashID)
			}
			continue
		}
		var rows map[string][]schedule.Schedule
		if bc.action == "schedule" {
			if rows, err = bc.schedulesOf(group); err != nil {
				// The group's entries cannot be planned; the items before may be scheduled already, so it fails alone.
				slog.ErrorContext(bc.ctx, "adminapi: bulk: schedules", "entry", cur.ID, "err", err)
				for _, e := range group {
					if seen[e.ID] {
						continue
					}
					seen[e.ID] = true
					item := bc.item(e)
					item.Outcome, item.Reason = "failed", reasonFailed
					out.Items = append(out.Items, item)
				}
				continue
			}
		}
		for _, e := range group {
			if seen[e.ID] {
				continue
			}
			seen[e.ID] = true
			version, ok := bc.sent[e.ID]
			if !ok {
				version = e.Version
			}
			it := bc.one(e, version, rows[e.ID])
			// A problem in a block names the block, as the editor's checklist does.
			where := bc.whereIn(e)
			for j := range it.Issues {
				it.Issues[j].Where = where(it.Issues[j].Pointer)
			}
			out.Items = append(out.Items, it)
		}
	}
	return out
}

// item is the answer about e before the call acts on it.
func (bc bulkCall) item(e module.Entry) BulkItemOut {
	return BulkItemOut{ID: e.ID, DocID: e.DocID, Locale: e.Locale, Title: entryTitle(bc.def, e), Live: e.Status == "published",
		Issues: []IssueOut{}}
}

// one publishes, unpublishes or schedules e, held at version, or tells whether it could (check); rows are e's
// schedules, for a schedule call. What makes the single operation skip or refuse is checked first, so a check and a
// run answer alike.
func (bc bulkCall) one(e module.Entry, version string, rows []schedule.Schedule) BulkItemOut {
	it := bc.item(e)
	set := func(outcome, reason string) BulkItemOut {
		it.Outcome, it.Reason = outcome, reason
		return it
	}
	if !bc.may {
		return set("failed", reasonNeedPublish)
	}
	if err := bc.needLocale(e.Locale); err != nil {
		bc.refused(&it, err)
		return it
	}
	if e.Version != version {
		return set("failed", reasonChanged)
	}
	live := e.Status == "published"
	switch bc.action {
	case "publish":
		if live && !e.Changed {
			return set("skipped", reasonLive)
		}
		withMedia, err := bc.withMediaIssues(e)
		if err != nil {
			bc.refused(&it, fail(bc.ctx, "media issues", err))
			return it
		}
		if len(withMedia.Issues) > 0 {
			bc.refused(&it, bc.entryErr(module.ValidationError{Errors: withMedia.Issues}))
			return it
		}
		if bc.check {
			return set("ready", "")
		}
		if _, err := bc.publishOne(e, version, ""); err != nil {
			bc.refused(&it, err)
			return it
		}
	case "unpublish":
		if !live {
			return set("skipped", reasonNotLive)
		}
		if bc.check {
			return set("ready", "")
		}
		if _, err := bc.unpublishOne(e.ID, version); err != nil {
			bc.refused(&it, err)
			return it
		}
	case "schedule":
		// As entries-schedule naming this entry alone: nothing to do and problems refuse it.
		p, _, _, err := bc.plan(e, true, false, rows, bc.pub, bc.unpub)
		if err != nil {
			bc.refused(&it, err)
			return it
		}
		if len(p.set) == 0 && len(p.drop) == 0 {
			return set("skipped", reasonNothing)
		}
		if bc.check {
			return set("ready", "")
		}
		if err := bc.apply([]schedulePlan{p}); err != nil {
			bc.refused(&it, fail(bc.ctx, "schedule", err))
			return it
		}
	}
	return set("done", "")
}

// trash moves the document of cur, its languages read as group (cur first), to the trash as entries-delete with all
// does, or tells whether it could (check). Every language is an item with the document's outcome; the trash id is
// empty unless it went.
func (bc bulkCall) trash(cur module.Entry, group []module.Entry) ([]BulkItemOut, string) {
	lead := bc.item(cur)
	var trashID string
	switch {
	case !bc.may:
		lead.Outcome, lead.Reason = "failed", reasonNeedDelete
	case cur.Version != bc.sent[cur.ID]:
		lead.Outcome, lead.Reason = "failed", reasonChanged
	default:
		if err := bc.mayDeleteDocument(cur, group); err != nil {
			bc.refused(&lead, err)
			break
		}
		if bc.check {
			lead.Outcome = "ready"
			break
		}
		id, err := bc.deleteDocument(cur, bc.sent[cur.ID])
		if err != nil {
			bc.refused(&lead, err)
			break
		}
		lead.Outcome, trashID = "done", id
	}
	out := make([]BulkItemOut, len(group))
	for i, e := range group {
		out[i] = bc.item(e)
		out[i].Outcome, out[i].Reason, out[i].Issues = lead.Outcome, lead.Reason, lead.Issues
	}
	return out, trashID
}

// refused sets the outcome of an item whose single operation answered err: a skip when there was nothing to do,
// else a failure with its reason (and the draft's problems).
func (bc bulkCall) refused(it *BulkItemOut, err error) {
	it.Outcome = "failed"
	var p *Problem
	if !errors.As(err, &p) {
		slog.ErrorContext(bc.ctx, "adminapi: bulk", "entry", it.ID, "err", err)
		it.Reason = reasonFailed
		return
	}
	switch p.Code {
	case "conflict":
		it.Reason = reasonChanged
	case "not_found":
		it.Reason = reasonNotFound
	case "forbidden":
		// A live language of a document going to the trash; the action's own permission is checked before.
		it.Reason = reasonNeedPublish
	case "in_use":
		it.Reason = reasonInUse
	case "fixed":
		it.Outcome, it.Reason = "skipped", reasonFixed
	case "not_published":
		it.Outcome, it.Reason = "skipped", reasonNotLive
	case "nothing_to_publish":
		it.Outcome, it.Reason = "skipped", reasonLive
	case "invalid_entry":
		it.Reason = reasonProblems
		for _, e := range p.Errors {
			it.Issues = append(it.Issues, IssueOut{Pointer: e.Location, Message: e.Message})
		}
	case "invalid_schedule":
		it.Reason = reasonOrder
	case "locale_scope":
		it.Reason = reasonLocale
	default:
		it.Reason = reasonFailed // a 500 was logged where it was made
	}
}
