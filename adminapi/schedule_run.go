package adminapi

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/auth"
	"openholm.com/core/events"
	"openholm.com/core/module"
	"openholm.com/core/notify"
	"openholm.com/core/schedule"
	"openholm.com/core/settings"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// The run of a due schedule: the job JobScheduledPublish publishes or unpublishes the entry
// as the person who set the time. A run that cannot be done for good (the draft has problems, the person can no
// longer publish) marks its row failed and mails the person; the row stays until they act on it.

// msgCannotPublish is the error of a run whose person is gone, disabled or lost the type's publish permission.
const msgCannotPublish = "the person who scheduled it can no longer publish"

// msgTypeGone is the error of a run whose type is no longer on the site (its module was switched off or removed).
const msgTypeGone = "the entry's type is not on the site"

// scheduledNote is the version note of a scheduled publish.
const scheduledNote = "Scheduled"

// issuesShown is how many problems a failed run's error names; the rest are counted.
const issuesShown = 3

// RunScheduled runs the due schedule id, the job JobScheduledPublish. It returns nil once the run is over: done,
// failed for good (the row says why and the person got a mail) or with nothing to do (the row was cancelled, moved
// later or failed meanwhile). An error is a fault the runner retries with its backoff; the row is left as it was.
func RunScheduled(ctx context.Context, d Deps, id int64) error {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Schedules == nil {
		return errors.New("adminapi: scheduled run: no schedule store")
	}
	row, err := d.Schedules.Get(ctx, id)
	if errors.Is(err, schedule.ErrNotFound) {
		return nil // cancelled meanwhile
	}
	if err != nil {
		return fmt.Errorf("adminapi: scheduled run: %w", err)
	}
	// A failed row waits for the person; a time set later meanwhile has a job of its own.
	if row.Failed || row.At.After(d.Now()) {
		return nil
	}
	st, err := d.Sites.ByID(ctx, row.SiteID)
	if errors.Is(err, site.ErrNotFound) {
		return dropRun(ctx, d, row)
	}
	if err != nil {
		return fmt.Errorf("adminapi: scheduled run: site: %w", err)
	}
	r := schedRun{d: d, row: row, site: st}
	def, ok, err := r.collection(ctx)
	if err != nil {
		return err
	}
	if !ok {
		// Looked up for the mail alone: no type, no permission to check.
		if _, err := r.person(ctx, module.CollectionDef{}); err != nil {
			return err
		}
		return r.fail(ctx, module.CollectionDef{}, module.Entry{ID: row.EntryID}, msgTypeGone)
	}
	cur, err := def.Impl.Get(ctx, st.ID, row.EntryID)
	if errors.Is(err, module.ErrEntryNotFound) {
		return dropRun(ctx, d, row) // in the trash or erased
	}
	if err != nil {
		return fmt.Errorf("adminapi: scheduled run: entry: %w", err)
	}
	may, err := r.person(ctx, def)
	if err != nil {
		return err
	}
	if !may {
		return r.fail(ctx, def, cur, msgCannotPublish)
	}
	return r.act(r.as(ctx, def))
}

// FailScheduled fails the due schedule id whose run kept erring until the runner gave up (the job's last attempt):
// the row says "could not run: " and cause, and the person gets the failure mail, so the run does not wait as queued
// with no job behind it. A row gone, failed or moved later meanwhile is left alone. What it cannot look up for the
// mail (the site, the type, the entry, the person) it does without; the row is failed all the same.
func FailScheduled(ctx context.Context, d Deps, id int64, cause error) error {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Schedules == nil {
		return errors.New("adminapi: scheduled run: no schedule store")
	}
	row, err := d.Schedules.Get(ctx, id)
	if errors.Is(err, schedule.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("adminapi: scheduled run: %w", err)
	}
	if row.Failed || row.At.After(d.Now()) {
		return nil
	}
	r := schedRun{d: d, row: row}
	var def module.CollectionDef
	e := module.Entry{ID: row.EntryID}
	if st, err := d.Sites.ByID(ctx, row.SiteID); err == nil {
		r.site = st
		if c, ok, err := r.collection(ctx); err == nil && ok {
			def = c
			if cur, err := c.Impl.Get(ctx, st.ID, row.EntryID); err == nil {
				e = cur
			}
		}
		_, _ = r.person(ctx, module.CollectionDef{}) // for the mail alone
	}
	return r.fail(ctx, def, e, "could not run: "+cause.Error())
}

// HealSchedules queues again the run of every queued schedule that has no waiting one: lost when its job ran out of
// retries before the row could fail, or to a version without schedules (a rollback and forward). The run is due at
// the row's time, or now when that has passed. The server calls it once at start; it returns how many it queued.
func HealSchedules(ctx context.Context, d Deps) (int, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Schedules == nil || d.Scheduler == nil {
		return 0, nil
	}
	lost, err := d.Schedules.Lost(ctx, JobScheduledPublish, scheduleKeyPrefix)
	if err != nil {
		return 0, fmt.Errorf("adminapi: heal schedules: %w", err)
	}
	if len(lost) == 0 {
		return 0, nil
	}
	now := d.Now().UTC()
	err = d.Schedules.InTx(ctx, func(ctx context.Context, tx bun.IDB) error {
		for _, r := range lost {
			at := r.At
			if at.Before(now) {
				at = now
			}
			if err := d.Scheduler.EnqueueAt(ctx, tx, JobScheduledPublish, r.SiteID, schedulePayload{ID: r.ID}, scheduleKey(r.ID), at); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("adminapi: heal schedules: %w", err)
	}
	return len(lost), nil
}

// schedRun is one run of a due schedule.
type schedRun struct {
	d    Deps
	row  schedule.Schedule
	site site.Site
	// user is the person who set the time, once found; found is false when the account is gone.
	user  auth.User
	found bool
}

// collection finds the type of the row, when it is on the site.
func (r *schedRun) collection(ctx context.Context) (module.CollectionDef, bool, error) {
	for _, def := range r.d.collections() {
		if def.Type != r.row.Type {
			continue
		}
		on, err := r.d.moduleOn(ctx, r.site.ID, OwnedCollection, def.Type)
		if err != nil {
			return module.CollectionDef{}, false, fmt.Errorf("adminapi: scheduled run: module switch: %w", err)
		}
		return def, on, nil
	}
	return module.CollectionDef{}, false, nil
}

// person looks up who set the time and reports whether they may still publish the type on the site: the account
// exists, is not disabled and holds the permission.
func (r *schedRun) person(ctx context.Context, def module.CollectionDef) (bool, error) {
	u, err := r.d.Auth.UserByID(ctx, r.row.CreatedBy)
	if errors.Is(err, auth.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("adminapi: scheduled run: user: %w", err)
	}
	r.user, r.found = u, true
	if u.DisabledAt != nil {
		return false, nil
	}
	ok, err := userCan(ctx, r.d, u, r.site.ID, def.Perms.Publish)
	if err != nil {
		return false, fmt.Errorf("adminapi: scheduled run: can: %w", err)
	}
	return ok, nil
}

// as is the collection call of the run, acting as the person on the site the way the guard sets a call up: the
// helpers that read the caller (UserFrom, SiteFrom, Can) and the stores that record the actor see them.
func (r *schedRun) as(ctx context.Context, def module.CollectionDef) collCall {
	ctx = context.WithValue(ctx, reqKey, &request{user: r.user, signedIn: true, authz: r.d.Authz})
	ctx = context.WithValue(ctx, siteKey, r.site)
	ctx = module.WithActor(ctx, module.Actor{UserID: r.user.ID})
	return collCall{ctx: ctx, d: r.d, def: def, user: r.user, site: r.site}
}

// act publishes or unpublishes the entry as it is now. A version conflict (someone saved in between) reads it again
// and tries once more; problems with the draft fail the run.
func (r *schedRun) act(c collCall) error {
	for try := 0; ; try++ {
		cur, err := c.def.Impl.Get(c.ctx, r.site.ID, r.row.EntryID)
		if errors.Is(err, module.ErrEntryNotFound) {
			return dropRun(c.ctx, r.d, r.row)
		}
		if err != nil {
			return fmt.Errorf("adminapi: scheduled run: entry: %w", err)
		}
		var e module.Entry
		event := events.ContentPublished
		switch r.row.Action {
		case schedule.ActionPublish:
			if cur.Status == "published" && !cur.Changed {
				return r.done(c.ctx) // nothing to publish
			}
			withMedia, err := c.withMediaIssues(cur)
			if err != nil {
				return fmt.Errorf("adminapi: scheduled run: media issues: %w", err)
			}
			if len(withMedia.Issues) > 0 {
				return r.fail(c.ctx, c.def, cur, issueText(withMedia.Issues, c.whereIn(cur)))
			}
			e, err = c.def.Impl.Publish(c.ctx, r.site.ID, cur.ID, cur.Version, scheduledNote, r.user.ID)
			if err == nil {
				break
			}
			if retry, out := r.refused(c, cur, err, try); !retry {
				return out
			}
			continue
		case schedule.ActionUnpublish:
			event = events.ContentUnpublished
			if cur.Status != "published" {
				return r.done(c.ctx) // not live
			}
			e, err = c.def.Impl.Unpublish(c.ctx, r.site.ID, cur.ID, cur.Version, r.user.ID)
			if errors.Is(err, module.ErrNotPublished) {
				return r.done(c.ctx)
			}
			if err == nil {
				break
			}
			if retry, out := r.refused(c, cur, err, try); !retry {
				return out
			}
			continue
		default:
			return r.fail(c.ctx, c.def, cur, "unknown action "+string(r.row.Action))
		}
		c.emit(event, e)
		return r.done(c.ctx)
	}
}

// refused decides what a refused publish or unpublish of cur leads to: retry (a first version conflict), or the run's
// result out: gone (the row is dropped), failed for good (problems) or an error to retry later.
func (r *schedRun) refused(c collCall, cur module.Entry, err error, try int) (retry bool, out error) {
	var ce module.ConflictError
	var vp *module.ValidationError
	var vv module.ValidationError
	switch {
	case errors.As(err, &ce) || errors.Is(err, module.ErrConflict):
		if try == 0 {
			return true, nil
		}
		return false, fmt.Errorf("adminapi: scheduled run: %w", err)
	case errors.Is(err, module.ErrEntryNotFound):
		return false, dropRun(c.ctx, r.d, r.row)
	case errors.As(err, &vp):
		return false, r.fail(c.ctx, c.def, cur, issueText(vp.Errors, c.whereIn(cur)))
	case errors.As(err, &vv):
		return false, r.fail(c.ctx, c.def, cur, issueText(vv.Errors, c.whereIn(cur)))
	}
	return false, fmt.Errorf("adminapi: scheduled run: %w", err)
}

// done removes the row of a run that succeeded, unless it was set again meanwhile.
func (r *schedRun) done(ctx context.Context) error {
	ok, err := r.d.Schedules.DeleteRun(ctx, r.row)
	if err != nil {
		return fmt.Errorf("adminapi: scheduled run: %w", err)
	}
	if ok {
		r.d.emitSchedule(ctx, r.row.SiteID, r.row.Type, r.row.EntryID, "", "")
	}
	return nil
}

// fail marks the row failed with msg and mails the person who set it (when the account is there and enabled). A row
// set again meanwhile is left alone: its new time runs on its own.
func (r *schedRun) fail(ctx context.Context, def module.CollectionDef, e module.Entry, msg string) error {
	ok, err := r.d.Schedules.FailRun(ctx, r.row, msg)
	if err != nil {
		return fmt.Errorf("adminapi: scheduled run: %w", err)
	}
	if ok {
		r.d.emitSchedule(ctx, r.row.SiteID, r.row.Type, r.row.EntryID, e.DocID, e.Locale)
	}
	if !ok || !r.found || r.user.DisabledAt != nil || r.user.Email == "" {
		return nil
	}
	loc, err := siteZone(ctx, r.d, r.site.ID)
	if err != nil {
		slog.WarnContext(ctx, "adminapi: scheduled run: site zone", "err", err)
	}
	r.d.sendUserMail(ctx, "scheduled run", scheduleFailMail(r.d.AdminHost, r.site, loc, def, e, r.row, msg, r.user.Email))
	return nil
}

// dropRun removes the row of an entry that is gone (or of a site that is gone) with any waiting run of it.
func dropRun(ctx context.Context, d Deps, row schedule.Schedule) error {
	err := d.Schedules.InTx(ctx, func(ctx context.Context, tx bun.IDB) error {
		if err := d.Schedules.Delete(ctx, tx, row.ID); err != nil {
			return err
		}
		if d.Scheduler == nil {
			return nil
		}
		return d.Scheduler.Cancel(ctx, tx, JobScheduledPublish, scheduleKey(row.ID))
	})
	if err != nil {
		return fmt.Errorf("adminapi: scheduled run: drop: %w", err)
	}
	d.emitSchedule(ctx, row.SiteID, row.Type, row.EntryID, "", "")
	return nil
}

// DropSchedules removes the schedules of one entry of a type, the given action or both when a is empty, and cancels
// their waiting runs, in one transaction; it returns how many there were. The app calls it when an entry goes to the
// trash or is erased; publishing or unpublishing by hand drops that action's. The caller announces the change.
func DropSchedules(ctx context.Context, store *schedule.Store, jobs Scheduler, siteID int64, typ, entryID string, a schedule.Action) (int, error) {
	n := 0
	err := store.InTx(ctx, func(ctx context.Context, tx bun.IDB) error {
		ids, err := store.DeleteEntry(ctx, tx, siteID, typ, entryID, a)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := jobs.Cancel(ctx, tx, JobScheduledPublish, scheduleKey(id)); err != nil {
				return err
			}
		}
		n = len(ids)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// dropSchedule removes the schedule of e of action a after the person did it by hand. The change is made already,
// so a failure is logged: a row left behind finds nothing to do when it runs.
func (c collCall) dropSchedule(e module.Entry, a schedule.Action) {
	if c.d.Schedules == nil || c.d.Scheduler == nil {
		return
	}
	n, err := DropSchedules(c.ctx, c.d.Schedules, c.d.Scheduler, c.site.ID, c.def.Type, e.ID, a)
	if err != nil {
		slog.ErrorContext(c.ctx, "adminapi: drop schedule", "entry", e.ID, "action", a, "err", err)
	}
	if n > 0 {
		c.d.emitSchedule(c.ctx, c.site.ID, c.def.Type, e.ID, e.DocID, e.Locale)
	}
}

// msgDraftProblems is the error of a run refused for problems that come without a message.
const msgDraftProblems = "the draft has problems"

// issueText is the error of a run refused for problems: the first issuesShown messages, then how many more;
// msgDraftProblems when none is named.
func issueText(issues []module.FieldError, where func(pointer string) string) string {
	n := min(len(issues), issuesShown)
	msgs := make([]string, n)
	for i := range n {
		msgs[i] = issues[i].Message
		if w := where(issues[i].Pointer); w != "" {
			msgs[i] = w + ": " + msgs[i]
		}
	}
	out := strings.Join(msgs, "; ")
	if more := len(issues) - n; more > 0 {
		out += " (+" + strconv.Itoa(more) + " more)"
	}
	return cmp.Or(out, msgDraftProblems)
}

// generalView is what the admin API reads of the core's General settings.
type generalView struct {
	TimeZone        string `json:"timeZone"`
	EditorListItems *int   `json:"editorListItems"`
	TelegramChatID  string `json:"telegramChatId"`
}

// siteGeneral reads the site's General settings; empty without a settings store or when the stored value is not an
// object.
func siteGeneral(ctx context.Context, d Deps, siteID int64) (generalView, error) {
	var g generalView
	if d.Settings == nil {
		return g, nil
	}
	raw, err := d.Settings.Get(ctx, siteID, settings.GeneralGroup)
	if err != nil {
		return g, err
	}
	if json.Unmarshal(raw, &g) != nil {
		return generalView{}, nil
	}
	return g, nil
}

// siteZone is the site's time zone (setting general.timeZone); UTC when unset, unknown or without a settings store.
func siteZone(ctx context.Context, d Deps, siteID int64) (*time.Location, error) {
	g, err := siteGeneral(ctx, d, siteID)
	if err != nil {
		return time.UTC, err
	}
	// A value the zone database does not know reads as UTC, like the dates the theme prints.
	return theme.Location(g.TimeZone), nil
}

// listItems is general.editorListItems: how many list items the editor shows under a closed block card (0: all);
// 5 when unset or out of range.
func (g generalView) listItems() int {
	if g.EditorListItems == nil || *g.EditorListItems < 0 || *g.EditorListItems > 50 {
		return 5
	}
	return *g.EditorListItems
}

// telegramChatID is general.telegramChatId, trimmed.
func (g generalView) telegramChatID() string { return strings.TrimSpace(g.TelegramChatID) }

// zoneStamp shows t as the admin does: "2026-12-08 09:00 · Kyiv · UTC+2", the offset that of the instant; a zone
// whose city is its offset ("UTC") is named once.
func zoneStamp(t time.Time, loc *time.Location) string {
	t = t.In(loc)
	name := loc.String()
	city := strings.ReplaceAll(name[strings.LastIndex(name, "/")+1:], "_", " ")
	_, off := t.Zone()
	offset := "UTC"
	if off != 0 {
		sign := "+"
		if off < 0 {
			sign, off = "-", -off
		}
		offset += sign + strconv.Itoa(off/3600)
		if m := off % 3600 / 60; m != 0 {
			offset += fmt.Sprintf(":%02d", m)
		}
	}
	zone := city + " · " + offset
	if city == offset {
		zone = offset
	}
	return t.Format("2006-01-02 15:04") + " · " + zone
}

// failMailNext is the failure mail's line on what happens to the row. The Scheduled list leaves out the types that
// are off on the site, so a run failed for that shows there again only once the module is back on.
func failMailNext(msg string) string {
	if msg == msgTypeGone {
		return "It shows in the site's Scheduled list again when the module is back on; until then nothing runs.\n"
	}
	return "It stays in the site's Scheduled list until you publish the entry, set the time again or dismiss it.\n"
}

// scheduleFailMail is the mail to the person whose scheduled run failed: which entry, on which site and language,
// when it was to run (in the site's zone), why, and where to fix it.
func scheduleFailMail(adminHost string, st site.Site, loc *time.Location, def module.CollectionDef, e module.Entry,
	row schedule.Schedule, msg, to string) notify.Mail {
	title := cmp.Or(entryTitle(def, e), e.Slug, e.ID)
	text := "The scheduled " + string(row.Action) + " of \"" + title + "\" failed; the entry is as it was.\n\n" +
		"Site: " + st.Name + "\n" +
		"Language: " + cmp.Or(e.Locale, "-") + "\n" +
		"Time: " + zoneStamp(row.At, loc) + "\n" +
		"Error: " + msg + "\n\n" + failMailNext(msg)
	if adminHost != "" && def.Type != "" {
		text += "\nOpen the entry: " + site.AdminURL(adminHost, "/c/"+def.Type+"/"+e.ID+"?site="+strconv.FormatInt(st.ID, 10)) + "\n"
	}
	return notify.Mail{
		To:      []string{to},
		Subject: "Scheduled " + string(row.Action) + " failed: " + title,
		Text:    text,
	}
}
