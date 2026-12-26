package app

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/changes"
	"openholm.com/core/db"
	"openholm.com/core/events"
	"openholm.com/core/instances"
	"openholm.com/core/live"
	"openholm.com/core/migrate"
)

// appendTimeout bounds an append to the change log made on a writer's goroutine (a request): a hung database must
// not hold it forever.
const appendTimeout = 5 * time.Second

// pollMargin is taken off changes.Window for the longest gap between two good polls that cannot have missed a row: the
// seconds of the at column are truncated, and a row may commit a little after its at.
const pollMargin = 2 * time.Second

// leaveTimeout bounds each of the last steps of a graceful stop: giving back the leases, then removing the instance
// row. Each has its own, so a slow release cannot leave the row behind.
const leaveTimeout = 5 * time.Second

// register enters this server in the register of copies (core_instances) with the latest migration version
// per owner of its build, once migrated, and beats every instances.BeatEvery in the background. leave gives back the
// leases this copy holds, stops the beats and removes the row: the last step of a graceful stop, so the copy stays
// live while its runs end.
func (a *App) register(ctx context.Context) (leave func(), err error) {
	status, err := migrate.Status(ctx, a.db, a.migrationSets())
	if err != nil {
		return nil, err
	}
	versions := make(map[string]int64, len(status))
	for _, s := range status {
		versions[s.Owner] = s.Latest
	}
	id, err := a.instances.Start(ctx, a.cfg.Release, versions)
	if err != nil {
		return nil, err
	}
	slog.Info("registered as a copy", "instance", id)
	bctx, stopBeats := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.instances.Run(bctx)
	}()
	return func() {
		rctx, cancel := context.WithTimeout(context.Background(), leaveTimeout)
		a.releaseLeases(rctx)
		cancel()
		stopBeats()
		<-done
		sctx, cancel := context.WithTimeout(context.Background(), leaveTimeout)
		defer cancel()
		if err := a.instances.Stop(sctx); err != nil {
			slog.Warn("remove the instance row; the other copies count it as dead after a while", "instance", id,
				"err", err, "after", instances.DeadAfter)
		}
	}, nil
}

// releaseLeases gives back what this copy holds for the others to take over at once, before its row goes: the job
// runs it gave up on at stop (jobs.Runner.ReleaseLeases). A failure is logged: the others queue them again once this
// copy counts as dead.
func (a *App) releaseLeases(ctx context.Context) {
	if err := a.jobs.ReleaseLeases(ctx); err != nil {
		slog.Warn("give back the job runs; the other copies queue them again after a while", "err", err,
			"after", instances.DeadAfter)
	}
}

// liveCopies lists the copies of Openholm registered on d as live. A database without core_instances (not migrated yet)
// has none.
func (a *App) liveCopies(ctx context.Context, d *bun.DB) ([]instances.Instance, error) {
	tables, err := db.Tables(ctx, d, "core_instances")
	if err != nil || !slices.Contains(tables, "core_instances") {
		return nil, err
	}
	return instances.New(d, a.now).Live(ctx)
}

// refuseLiveCopies refuses cmd on d while copies of Openholm are registered there as live: it needs the database to
// itself.
func (a *App) refuseLiveCopies(ctx context.Context, d *bun.DB, cmd string) error {
	live, err := a.liveCopies(ctx, d)
	if err != nil {
		return fmt.Errorf("%s: %w", cmd, err)
	}
	if len(live) == 0 {
		return nil
	}
	ids := make([]string, len(live))
	for i, in := range live {
		ids[i] = in.ID
	}
	return fmt.Errorf("%s: %d Openholm copies are running on this database (%s); stop them first", cmd, len(live),
		strings.Join(ids, ", "))
}

// appendEvent is the bus's outbox: an event with a cache handler (SubscribeEverywhere) goes to the change log, for the
// other copies to replay. A failure is logged and leaves a flush owed: the change committed, and the poll loop tells
// the other copies to drop every cache instead (payFlush).
func (a *App) appendEvent(ctx context.Context, e events.Event) {
	ctx, cancel := context.WithTimeout(ctx, appendTimeout)
	defer cancel()
	if err := a.changes.Append(ctx, changes.KindEvent, &e); err != nil {
		a.owedFlush.Store(true)
		slog.ErrorContext(ctx, "the other copies were not told about a change; a flush follows", "event", e.Name,
			"site", e.SiteID, "err", err)
	}
}

// appendChange appends a change of kind without an event (the site store's cache); a failure is logged and leaves a
// flush owed, as in appendEvent.
func (a *App) appendChange(ctx context.Context, kind string) {
	ctx, cancel := context.WithTimeout(ctx, appendTimeout)
	defer cancel()
	if err := a.changes.Append(ctx, kind, nil); err != nil {
		a.owedFlush.Store(true)
		slog.ErrorContext(ctx, "the other copies were not told about a change; a flush follows", "kind", kind, "err", err)
	}
}

// payFlush appends the flush row an append that failed left owed (appendEvent, appendChange): the other copies then
// drop every cache. It runs with each poll until the row gets through; a failure is logged and tried at the next one.
// The flag is cleared before the append, so a failure meanwhile owes another.
func (a *App) payFlush(ctx context.Context) {
	if !a.owedFlush.Swap(false) {
		return
	}
	actx, cancel := context.WithTimeout(ctx, appendTimeout)
	defer cancel()
	if err := a.changes.Append(actx, changes.KindFlush, nil); err != nil {
		a.owedFlush.Store(true)
		slog.WarnContext(ctx, "change log: the owed flush failed; trying at the next poll", "err", err)
	}
}

// staleWarnEvery spaces the warnings of a stall of the change log polls: the first at once, then one a minute.
const staleWarnEvery = time.Minute

// applyChanges polls the change log once and drops here what the other copies' and the CLI commands' changes dropped
// there: an event replays its cache handlers (never the indexes or other database writers, which ran where it was
// published), sites clears the site store's cache, flush clears every cache and queues a variant scan (a CLI write may
// have left files without variants).
//
// It fails closed: when the last good poll is more than changes.Window - pollMargin ago (the copy stalled, or the polls
// failed), rows may have left the window unseen, so every cache is dropped, on each failed poll and on the next good
// one. The first poll after the start counts from that poll: the window covers the seconds since the start, and
// nothing was cached before it. A stall is logged at once, then once a minute while it lasts.
//
// First it pays a flush that a failed append of this copy left owed (payFlush).
func (a *App) applyChanges(ctx context.Context) error {
	a.payFlush(ctx)
	now := a.now()
	if a.lastPoll.IsZero() {
		a.lastPoll = now
	}
	stale := now.Sub(a.lastPoll) > changes.Window-pollMargin
	cs, err := a.changes.Poll(ctx)
	if stale {
		if a.staleWarned.IsZero() || now.Sub(a.staleWarned) >= staleWarnEvery {
			a.staleWarned = now
			slog.WarnContext(ctx, "change log: no good poll for too long, dropping every cache", "since", a.lastPoll)
		}
		a.dropLocalCaches()
	}
	if err != nil {
		return err
	}
	if !stale {
		a.staleWarned = time.Time{}
	}
	a.lastPoll = now
	for _, c := range cs {
		switch c.Kind {
		case changes.KindEvent:
			if c.Event == nil {
				slog.WarnContext(ctx, "change log: an event row that cannot be read, skipped", "id", c.ID)
				continue
			}
			a.events.Replay(ctx, *c.Event)
		case changes.KindSites:
			a.sites.InvalidateLocal()
		case changes.KindFlush:
			a.dropLocalCaches()
			a.enqueueScan(ctx)
		default: // a newer release's kind
			slog.WarnContext(ctx, "change log: unknown kind, skipped", "id", c.ID, "kind", c.Kind)
		}
	}
	return nil
}

// dropLocalCaches drops this process's caches of database rows: the site store's, the sites' text overrides and the
// render cache. The open admin tabs read again too.
func (a *App) dropLocalCaches() {
	a.sites.InvalidateLocal()
	a.textCache.dropAll()
	a.cache.DropAll()
	a.live.Publish(live.Signal{Name: live.Resync})
}

// followChanges applies the change log every changes.PollEvery and prunes it every changes.PruneEvery until ctx is
// done (serve only). A failed poll or prune is logged; the next one tries again.
func (a *App) followChanges(ctx context.Context) {
	t := time.NewTicker(changes.PollEvery)
	defer t.Stop()
	var pruned time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := a.applyChanges(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("change log: poll failed", "err", err)
		}
		if now := a.now(); now.Sub(pruned) >= changes.PruneEvery {
			pruned = now
			if err := a.changes.Prune(ctx); err != nil && ctx.Err() == nil {
				slog.Warn("change log: prune failed", "err", err)
			}
		}
	}
}
