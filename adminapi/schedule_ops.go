package adminapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/uptrace/bun"

	"openholm.com/core/auth"
	"openholm.com/core/module"
	"openholm.com/core/schedule"
	"openholm.com/core/site"
)

// Scheduled publishing: an entry's publish and unpublish times are set, cleared and read
// here; the job JobScheduledPublish does the work when one is due. Setting and cancelling need the type's publish
// permission, and the site's list shows the types the person may publish.

// JobScheduledPublish runs one due schedule; its payload is {"id": <schedule id>}, its dedupe key scheduleKey(id).
const JobScheduledPublish = "core.scheduled_publish"

// Scheduler is what schedule ops need of the job runner (*jobs.Runner).
type Scheduler interface {
	EnqueueAt(ctx context.Context, db bun.IDB, name string, siteID int64, payload any, dedupe string, at time.Time) error
	Cancel(ctx context.Context, db bun.IDB, name, dedupe string) error
}

// scheduleKeyPrefix starts the dedupe key of a schedule's job; the schedule id follows.
const scheduleKeyPrefix = "schedule:"

// scheduleKey is the dedupe key of a schedule's job: one waiting run per schedule, moved when its time changes.
func scheduleKey(id int64) string { return scheduleKeyPrefix + strconv.FormatInt(id, 10) }

// schedulePayload is the payload of a JobScheduledPublish run.
type schedulePayload struct {
	ID int64 `json:"id"`
}

// ScheduleFailOut is a scheduled run that failed: it stays until the person sets the time again, publishes by hand
// or dismisses it.
type ScheduleFailOut struct {
	Action string `json:"action" enum:"publish,unpublish"`
	At     string `json:"at" doc:"When the run failed; UTC, 2006-01-02T15:04:05Z"`
	Error  string `json:"error"`
}

// ScheduleOut is what is scheduled on an entry.
type ScheduleOut struct {
	PublishAt   *string          `json:"publishAt" doc:"The pending publish, UTC, 2006-01-02T15:04:05Z; null when none"`
	UnpublishAt *string          `json:"unpublishAt" doc:"The pending unpublish, UTC; null when none"`
	Failed      *ScheduleFailOut `json:"failed" doc:"A run that failed; null when none"`
}

// scheduleOf renders an entry's schedule rows; nil when it has none. A failed row is not pending: it shows as
// failed alone (the first, should both have failed).
func scheduleOf(rows []schedule.Schedule) *ScheduleOut {
	if len(rows) == 0 {
		return nil
	}
	ts := func(t time.Time) *string {
		s := t.UTC().Format(timeLayout)
		return &s
	}
	out := &ScheduleOut{}
	for _, r := range rows {
		switch {
		case r.Failed:
			if out.Failed == nil {
				when := r.At
				if r.FailedAt != nil {
					when = *r.FailedAt
				}
				out.Failed = &ScheduleFailOut{Action: string(r.Action), At: *ts(when), Error: r.Error}
			}
		case r.Action == schedule.ActionPublish:
			out.PublishAt = ts(r.At)
		case r.Action == schedule.ActionUnpublish:
			out.UnpublishAt = ts(r.At)
		}
	}
	return out
}

// schedulesOf reads the schedules of entries of the call's type, keyed by entry id, in one query; nil without a
// schedule store. Rows of another type with the same entry id are left out.
func (c collCall) schedulesOf(entries []module.Entry) (map[string][]schedule.Schedule, error) {
	if c.d.Schedules == nil {
		return nil, nil
	}
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.ID != "" {
			ids = append(ids, e.ID)
		}
	}
	all, err := c.d.Schedules.ForEntries(c.ctx, c.site.ID, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]schedule.Schedule, len(all))
	for id, rows := range all {
		for _, r := range rows {
			if r.Type == c.def.Type {
				out[id] = append(out[id], r)
			}
		}
	}
	return out, nil
}

// optTime is a time of a schedule request: left out (keep what is set), null (clear it) or a time, kept to the
// minute in UTC.
type optTime struct {
	sent bool
	at   *time.Time
}

func (o *optTime) UnmarshalJSON(b []byte) error {
	o.sent = true
	if string(b) == "null" {
		o.at = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return err
	}
	t = t.UTC().Truncate(time.Minute)
	o.at = &t
	return nil
}

// Schema documents the field as a nullable RFC 3339 time.
func (optTime) Schema(huma.Registry) *huma.Schema {
	return &huma.Schema{Type: huma.TypeString, Format: "date-time", Nullable: true}
}

// set is the time asked for; zero when the request sets none.
func (o optTime) set() time.Time {
	if o.at == nil {
		return time.Time{}
	}
	return *o.at
}

// clear reports whether the request clears the time.
func (o optTime) clear() bool { return o.sent && o.at == nil }

type scheduleIn struct {
	Site int64  `path:"site"`
	Type string `path:"type"`
	ID   string `path:"id"`
	Body struct {
		PublishAt   optTime `json:"publishAt,omitempty" required:"false" doc:"When the draft goes live, RFC 3339, kept to the minute: 1 minute to 1 year ahead; null clears it; left out, it stays as it is"`
		UnpublishAt optTime `json:"unpublishAt,omitempty" required:"false" doc:"When the entry leaves the site, after the publish when both are set; null clears it; left out, it stays as it is"`
		Languages   string  `json:"languages,omitempty" required:"false" enum:"this,all" default:"this" doc:"this: the entry alone; all: every language of its document that has something to do, the rest named in skipped"`
	}
}

// ScheduleSkipOut is a language of the document that a "languages: all" call left alone, and why.
type ScheduleSkipOut struct {
	ID     string `json:"id"`
	Locale string `json:"locale"`
	Action string `json:"action" enum:"publish,unpublish"`
	// nothing_to_publish: live and unchanged; issues: the draft has problems; not_live: an unpublish of an entry that
	// is not live and has no publish pending; order: the unpublish would not come after the publish.
	Reason string `json:"reason" enum:"nothing_to_publish,issues,not_live,order"`
}

// ScheduledOut is the answer of a schedule call.
type ScheduledOut struct {
	Entries []EntryOut        `json:"entries" nullable:"false" doc:"The entry named first, then the other languages the call changed"`
	Skipped []ScheduleSkipOut `json:"skipped" nullable:"false"`
}

type scheduledResp struct{ Body ScheduledOut }

type unscheduleIn struct {
	Site   int64  `path:"site"`
	Type   string `path:"type"`
	ID     string `path:"id"`
	Action string `query:"action" required:"true" enum:"publish,unpublish"`
}

// ScheduleRowOut is one schedule of the site's list.
type ScheduleRowOut struct {
	ID        int64   `json:"id"`
	Type      string  `json:"type" doc:"The collection type, e.g. pages.page"`
	TypeLabel string  `json:"typeLabel" doc:"The type's name for one entry: a string key of the admin's dictionary; the text itself when it has none"`
	EntryID   string  `json:"entryId"`
	DocID     string  `json:"docId"`
	Locale    string  `json:"locale"`
	Title     string  `json:"title"`
	Action    string  `json:"action" enum:"publish,unpublish"`
	At        string  `json:"at" doc:"When it runs (or was to run); UTC, 2006-01-02T15:04:05Z"`
	ByID      int64   `json:"byId" doc:"Who set it; the run acts as them"`
	ByName    string  `json:"byName" doc:"Empty when the account is gone"`
	Failed    bool    `json:"failed"`
	Error     string  `json:"error" doc:"Why the run failed; empty unless failed"`
	FailedAt  *string `json:"failedAt" doc:"UTC; null unless failed"`
}

type schedulesResp struct{ Body []ScheduleRowOut }

// schedulePlan is what a schedule call does to one entry: the times it sets and the rows it removes.
type schedulePlan struct {
	e    module.Entry
	set  map[schedule.Action]time.Time
	drop []schedule.Schedule
}

// invalidSchedule answers 422 for times schedule.Validate refused; any other error is a failure.
func invalidSchedule(ctx context.Context, err error) error {
	var vv module.ValidationError
	if !errors.As(err, &vv) {
		return fail(ctx, "validate", err)
	}
	errs := make([]error, len(vv.Errors))
	for i, f := range vv.Errors {
		errs[i] = fieldErr(f.Pointer, f.Message)
	}
	return problem(http.StatusUnprocessableEntity, "invalid_schedule", "the times cannot be scheduled", errs...)
}

// orderMsg is the message of an unpublish that does not come after the publish, as schedule.Validate words it.
const orderMsg = "must be after the publish time"

// plan decides what a schedule call does to e. main is the entry the call names: its problems and a wrong order
// refuse the call (err), where another language is skipped with a reason. Having nothing to do (live and unchanged
// for a publish, not live for an unpublish) refuses the call too when it names one language; with all, the named
// entry is skipped like the others and soft is the refusal the call answers should no language get a time.
func (c collCall) plan(e module.Entry, main, all bool, rows []schedule.Schedule, pub, unpub optTime) (p schedulePlan, skipped []ScheduleSkipOut, soft, err error) {
	p = schedulePlan{e: e, set: map[schedule.Action]time.Time{}}
	skip := func(a schedule.Action, reason string) {
		skipped = append(skipped, ScheduleSkipOut{ID: e.ID, Locale: e.Locale, Action: string(a), Reason: reason})
	}
	// idle handles the named entry having nothing to do: a refusal alone, or a skip with the refusal kept.
	idle := func(refusal error) bool {
		if main && !all {
			return true
		}
		if main && soft == nil {
			soft = refusal
		}
		return false
	}
	pending := map[schedule.Action]time.Time{}
	have := map[schedule.Action]schedule.Schedule{}
	for _, r := range rows {
		have[r.Action] = r
		if !r.Failed {
			pending[r.Action] = r.At
		}
	}
	live := e.Status == "published"

	// The publish: something to publish, and no problems, as publishing asks.
	if at := pub.set(); !at.IsZero() {
		withMedia, err := c.withMediaIssues(e)
		if err != nil {
			return p, nil, nil, fail(c.ctx, "media issues", err)
		}
		// An unpublish this call leaves pending must still come after.
		un, kept := pending[schedule.ActionUnpublish]
		switch {
		case live && !e.Changed:
			refusal := problem(http.StatusUnprocessableEntity, "nothing_to_publish", "the entry is live and unchanged",
				fieldErr("/publishAt", "the entry is live and unchanged"))
			if idle(refusal) {
				return p, nil, nil, refusal
			}
			skip(schedule.ActionPublish, "nothing_to_publish")
		case len(withMedia.Issues) > 0:
			if main {
				return p, nil, nil, c.entryErr(module.ValidationError{Errors: withMedia.Issues})
			}
			skip(schedule.ActionPublish, "issues")
		case !unpub.sent && kept && !un.After(at):
			if main {
				return p, nil, nil, problem(http.StatusUnprocessableEntity, "invalid_schedule", "the times cannot be scheduled",
					fieldErr("/unpublishAt", orderMsg))
			}
			skip(schedule.ActionPublish, "order")
		default:
			p.set[schedule.ActionPublish] = at
		}
	}
	if r, ok := have[schedule.ActionPublish]; ok && pub.clear() {
		p.drop = append(p.drop, r)
	}

	// The publish the unpublish follows: the one set now, else the one pending unless cleared.
	effPub, ok := p.set[schedule.ActionPublish]
	if !ok && !pub.clear() {
		effPub = pending[schedule.ActionPublish]
	}
	if at := unpub.set(); !at.IsZero() {
		switch {
		case !live && effPub.IsZero():
			refusal := problem(http.StatusUnprocessableEntity, "not_published", "the entry is not published",
				fieldErr("/unpublishAt", "the entry is not live and no publish is scheduled"))
			if idle(refusal) {
				return p, nil, nil, refusal
			}
			skip(schedule.ActionUnpublish, "not_live")
		case !effPub.IsZero() && !at.After(effPub):
			if main {
				return p, nil, nil, problem(http.StatusUnprocessableEntity, "invalid_schedule", "the times cannot be scheduled",
					fieldErr("/unpublishAt", orderMsg))
			}
			skip(schedule.ActionUnpublish, "order")
		default:
			p.set[schedule.ActionUnpublish] = at
		}
	}
	if r, ok := have[schedule.ActionUnpublish]; ok && unpub.clear() {
		p.drop = append(p.drop, r)
	}
	return p, skipped, soft, nil
}

// apply writes the plans in one transaction: each row removed loses its waiting job, each row set gets one due at
// its time (moved when it was there). Then it announces the entries whose schedule changed.
func (c collCall) apply(plans []schedulePlan) error {
	err := c.d.Schedules.InTx(c.ctx, func(ctx context.Context, tx bun.IDB) error {
		for _, p := range plans {
			for _, r := range p.drop {
				if err := c.d.Schedules.Delete(ctx, tx, r.ID); err != nil {
					return err
				}
				if err := c.d.Scheduler.Cancel(ctx, tx, JobScheduledPublish, scheduleKey(r.ID)); err != nil {
					return err
				}
			}
			for _, a := range []schedule.Action{schedule.ActionPublish, schedule.ActionUnpublish} {
				at, ok := p.set[a]
				if !ok {
					continue
				}
				row, err := c.d.Schedules.Set(ctx, tx, c.site.ID, c.def.Type, p.e.ID, a, at, c.user.ID)
				if err != nil {
					return err
				}
				if err := c.d.Scheduler.EnqueueAt(ctx, tx, JobScheduledPublish, c.site.ID, schedulePayload{ID: row.ID}, scheduleKey(row.ID), at); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, p := range plans {
		if len(p.set)+len(p.drop) > 0 {
			c.d.emitSchedule(c.ctx, c.site.ID, c.def.Type, p.e.ID, p.e.DocID, p.e.Locale)
		}
	}
	return nil
}

// scheduleTypes are the collection calls of the types on the site whose publish permission the person holds, by
// type: the types whose schedules they see.
func scheduleTypes(ctx context.Context, d Deps, u auth.User, st site.Site) (map[string]collCall, error) {
	out := map[string]collCall{}
	for _, def := range d.collections() {
		if on, err := d.moduleOn(ctx, st.ID, OwnedCollection, def.Type); err != nil {
			return nil, fail(ctx, "module switch", err)
		} else if !on {
			continue
		}
		c := collCall{ctx: ctx, d: d, def: def, user: u, site: st, scope: &localeScope{}}
		ok, err := c.can(def.Perms.Publish)
		if err != nil {
			return nil, err
		}
		if ok {
			out[def.Type] = c
		}
	}
	return out, nil
}

// shownSchedule is a schedule of the site's list with its entry.
type shownSchedule struct {
	schedule.Schedule
	entry module.Entry
}

// visibleSchedules are the site's schedules of the types the person may publish, by time, with their entries. A row
// whose entry is gone (in the trash or erased: its schedules go with it) is left out, so the list and the menu's count
// agree.
func visibleSchedules(ctx context.Context, d Deps, u auth.User, st site.Site) ([]shownSchedule, map[string]collCall, error) {
	types, err := scheduleTypes(ctx, d, u, st)
	if err != nil {
		return nil, nil, err
	}
	all, err := d.Schedules.List(ctx, st.ID)
	if err != nil {
		return nil, nil, fail(ctx, "schedules", err)
	}
	var out []shownSchedule
	for _, r := range all {
		c, ok := types[r.Type]
		if !ok {
			continue
		}
		e, err := c.def.Impl.Get(ctx, st.ID, r.EntryID)
		if errors.Is(err, module.ErrEntryNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, fail(ctx, "schedule entry", err)
		}
		out = append(out, shownSchedule{Schedule: r, entry: e})
	}
	return out, types, nil
}

// scheduleCount is the number of the site's schedules the person sees and how many of them failed, for the menu;
// 0 for an API token, which never opens the screen, and without a schedule store. A count that cannot be read is 0:
// the menu matters more than its item.
func (d Deps) scheduleCount(ctx context.Context, u auth.User, st site.Site) (all, failed int) {
	if _, tok := TokenFrom(ctx); tok || d.Schedules == nil {
		return 0, 0
	}
	rows, _, err := visibleSchedules(ctx, d, u, st)
	if err != nil {
		return 0, 0
	}
	for _, r := range rows {
		if r.Failed {
			failed++
		}
	}
	return len(rows), failed
}

// needSchedules refuses when the API was built without the schedules (a test's Deps).
func (d Deps) needSchedules(ctx context.Context) error {
	if d.Schedules == nil || d.Scheduler == nil {
		return fail(ctx, "schedules", errors.New("no schedule store"))
	}
	return nil
}

func registerScheduleOps(api huma.API, d Deps) {
	const base = "/sites/{site}/collections/{type}/entries"
	publish := Access{SiteMember: true, Token: TokenPublish} // as publishing: with a token only when it may publish
	tags := []string{"collections"}

	Register(api, publish, huma.Operation{
		OperationID: "entries-schedule", Method: http.MethodPut, Path: base + "/{id}/schedule", Tags: tags,
		Summary: "Set or clear when the entry is published and unpublished; a publish is refused (422) while the draft has issues, " +
			"its files' included, and an unpublish needs a live entry or a publish before it",
		Description: "Times are kept to the minute, 1 minute to 1 year ahead. Setting a time again moves it. With languages all, " +
			"every language of the document that has something to do gets the times; the rest are listed in skipped.",
	}, func(ctx context.Context, in *scheduleIn) (*scheduledResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.need(c.def.Perms.Publish); err != nil {
			return nil, err
		}
		if err := d.needSchedules(ctx); err != nil {
			return nil, err
		}
		cur, err := c.def.Impl.Get(ctx, c.site.ID, in.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		if err := c.needLocale(cur.Locale); err != nil {
			return nil, err
		}
		pub, unpub := in.Body.PublishAt, in.Body.UnpublishAt
		if err := schedule.Validate(d.Now().UTC(), pub.set(), unpub.set()); err != nil {
			return nil, invalidSchedule(ctx, err)
		}
		targets := []module.Entry{cur}
		if in.Body.Languages == "all" {
			for _, l := range cur.Languages {
				if l.ID == "" || l.ID == cur.ID {
					continue
				}
				e, err := c.def.Impl.Get(ctx, c.site.ID, l.ID)
				if errors.Is(err, module.ErrEntryNotFound) {
					continue // gone meanwhile
				}
				if err != nil {
					return nil, c.entryErr(err)
				}
				// A language outside the person's languages refuses the whole call: nothing is scheduled for the others.
				if err := c.needLocale(e.Locale); err != nil {
					return nil, err
				}
				targets = append(targets, e)
			}
		}
		existing, err := c.schedulesOf(targets)
		if err != nil {
			return nil, fail(ctx, "schedules", err)
		}
		out := ScheduledOut{Entries: []EntryOut{}, Skipped: []ScheduleSkipOut{}}
		var plans []schedulePlan
		var refusal error // the named entry's, when it has nothing to do in an all call
		changed := []module.Entry{}
		sets := 0
		for i, e := range targets {
			p, skipped, soft, err := c.plan(e, i == 0, in.Body.Languages == "all", existing[e.ID], pub, unpub)
			if err != nil {
				return nil, err
			}
			if soft != nil {
				refusal = soft
			}
			out.Skipped = append(out.Skipped, skipped...)
			sets += len(p.set)
			if i == 0 || len(p.set) > 0 || len(p.drop) > 0 {
				plans = append(plans, p)
				changed = append(changed, e)
			}
		}
		// A call that sets a time no language takes changes nothing and answers why the named entry could not.
		if wants := !pub.set().IsZero() || !unpub.set().IsZero(); wants && sets == 0 {
			if refusal == nil {
				refusal = problem(http.StatusUnprocessableEntity, "nothing_to_schedule", "no language of the document can take the times")
			}
			return nil, refusal
		}
		if err := c.apply(plans); err != nil {
			return nil, fail(ctx, "schedule", err)
		}
		for i, e := range changed {
			if changed[i], err = c.withMediaIssues(e); err != nil {
				return nil, fail(ctx, "media issues", err)
			}
		}
		if out.Entries, err = c.out(changed...); err != nil {
			return nil, err
		}
		return &scheduledResp{Body: out}, nil
	})

	Register(api, publish, huma.Operation{
		OperationID: "entries-unschedule", Method: http.MethodDelete, Path: base + "/{id}/schedule", Tags: tags,
		Summary: "Cancel the entry's scheduled publish or unpublish, or dismiss one that failed; nothing scheduled is not an error",
	}, func(ctx context.Context, in *unscheduleIn) (*entryResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.need(c.def.Perms.Publish); err != nil {
			return nil, err
		}
		if err := d.needSchedules(ctx); err != nil {
			return nil, err
		}
		cur, err := c.def.Impl.Get(ctx, c.site.ID, in.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		if err := c.needLocale(cur.Locale); err != nil {
			return nil, err
		}
		existing, err := c.schedulesOf([]module.Entry{cur})
		if err != nil {
			return nil, fail(ctx, "schedules", err)
		}
		p := schedulePlan{e: cur}
		for _, r := range existing[cur.ID] {
			if r.Action == schedule.Action(in.Action) {
				p.drop = append(p.drop, r)
			}
		}
		if err := c.apply([]schedulePlan{p}); err != nil {
			return nil, fail(ctx, "unschedule", err)
		}
		return c.one(cur)
	})

	Register(api, Access{SiteMember: true}, huma.Operation{
		OperationID: "schedules-list", Method: http.MethodGet, Path: "/sites/{site}/schedules", Tags: []string{"schedules"},
		Summary: "The site's scheduled publishes and unpublishes, of the types the person may publish, by time (failed ones first among equal times)",
	}, func(ctx context.Context, _ *siteParam) (*schedulesResp, error) {
		u, _ := UserFrom(ctx)
		st, _ := SiteFrom(ctx)
		if err := d.needSchedules(ctx); err != nil {
			return nil, err
		}
		rows, types, err := visibleSchedules(ctx, d, u, st)
		if err != nil {
			return nil, err
		}
		var ids []int64
		seen := map[int64]bool{}
		for _, r := range rows {
			if !seen[r.CreatedBy] {
				seen[r.CreatedBy] = true
				ids = append(ids, r.CreatedBy)
			}
		}
		names, err := d.Auth.UserNames(ctx, ids)
		if err != nil {
			return nil, fail(ctx, "user names", err)
		}
		out := make([]ScheduleRowOut, 0, len(rows))
		for _, r := range rows {
			c, e := types[r.Type], r.entry
			row := ScheduleRowOut{
				ID: r.ID, Type: r.Type, TypeLabel: cmp.Or(c.def.Labels.Singular, c.def.Label), EntryID: r.EntryID, DocID: e.DocID,
				Locale: e.Locale, Title: entryTitle(c.def, e), Action: string(r.Action), At: r.At.UTC().Format(timeLayout),
				ByID: r.CreatedBy, ByName: names[r.CreatedBy], Failed: r.Failed, Error: r.Error, FailedAt: stamp(r.FailedAt),
			}
			out = append(out, row)
		}
		return &schedulesResp{Body: out}, nil
	})
}
