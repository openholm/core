package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"openholm.com/core/adminapi"
	"openholm.com/core/backup"
	"openholm.com/core/events"
	"openholm.com/core/jobs"
	"openholm.com/core/media"
	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// The core's background jobs.
const (
	jobBackup         = "core.backup"              // the daily backup
	jobMediaPurge     = "core.media_purge"         // the trash and cache purge
	jobVariants       = "core.variants"            // one file's variants, payload {"pid"}; heavy, deduped by pid
	jobVariantsScan   = "core.variants_scan"       // queues jobVariants and jobVariantUpload for every file that needs them
	jobVariantUpload  = "core.variant_upload"      // one file's variants to the bucket, payload {"pid"}; heavy, deduped by pid
	jobStorageDeletes = "core.storage_deletes"     // the queued deletes of bucket objects; nothing to do with storage local
	jobContentTrash   = "core.content_trash_purge" // erases the documents trash older than module.TrashDays
	jobThrottlePrune  = "core.throttle_prune"      // forgets the sign-in and token failures older than their window
	scanKey           = "scan"
)

// backupTimeout is the backup's run limit, stated rather than the 10 min default: a large database on a slow
// disk may need more; a stuck copy still ends and retries.
const backupTimeout = 30 * time.Minute

// deletesDelay is how long after a change queued bucket deletes their job runs (App.deletesDelay). The change's request
// publishes its event first, so no cached page keeps naming a deleted object; a bulk action gets one run.
const deletesDelay = 3 * time.Second

// hideTimeout keeps a bucket that hangs while trashed files are hidden from holding up the rest of the daily purge.
const hideTimeout = 2 * time.Minute

// variantsPayload is the payload of jobVariants and jobVariantUpload.
type variantsPayload struct {
	PID string `json:"pid"`
}

// defineCoreJobs defines the core's jobs on a.jobs.
func (a *App) defineCoreJobs() error {
	defs := []jobs.Def{
		{Name: jobMediaPurge, Schedule: "daily 04:00", Run: func(ctx context.Context, _ jobs.Job) error { return a.purgeMedia(ctx) }},
		{Name: jobVariants, Heavy: true, Run: a.variantsJob},
		{Name: jobVariantsScan, Run: a.scanVariants},
		// Heavy though it encodes nothing: a bucket that hangs, or many files, must not hold both job slots.
		{Name: jobVariantUpload, Heavy: true, Run: a.variantUploadJob},
		{Name: jobStorageDeletes, Schedule: "every 15m", Run: a.storageDeletesJob},
		{Name: jobContentTrash, Schedule: "daily 04:15", Run: func(ctx context.Context, _ jobs.Job) error { return a.purgeContentTrash(ctx) }},
		// Privacy: the failures name addresses and emails, so they do not stay long.
		{Name: jobThrottlePrune, Schedule: "every 15m", Run: func(ctx context.Context, _ jobs.Job) error { return a.throttle.Prune(ctx) }},
		// One due schedule, payload {"id"}, queued by the admin API's schedule calls: it publishes or unpublishes as
		// the person who set it.
		{Name: adminapi.JobScheduledPublish, Run: a.scheduledPublishJob},
	}
	// The daily backup copies the SQLite file; on Postgres the database provider's backups take its place.
	if !a.postgres() {
		defs = append(defs, jobs.Def{Name: jobBackup, Schedule: "daily 03:30", Timeout: backupTimeout, Run: a.backupJob})
	}
	for _, d := range defs {
		d.Module = "core"
		if err := a.jobs.Define(d); err != nil {
			return err
		}
	}
	return nil
}

// scheduledPublishJob is adminapi.JobScheduledPublish: it runs the schedule its payload names. When the last attempt
// errs too (a timeout counts, the server's stop does not), the runner gives up on the job, so the row is failed with
// the error and the person mailed: it must not wait as queued with no job behind it.
func (a *App) scheduledPublishJob(ctx context.Context, j jobs.Job) error {
	var p struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(j.Payload, &p); err != nil || p.ID == 0 {
		return fmt.Errorf("payload %s: want {\"id\": N}", j.Payload)
	}
	d := a.scheduleDeps()
	err := adminapi.RunScheduled(ctx, d, p.ID)
	if err != nil && j.Attempt >= jobs.MaxAttempts() && !errors.Is(ctx.Err(), context.Canceled) {
		if ferr := adminapi.FailScheduled(context.WithoutCancel(ctx), d, p.ID, err); ferr != nil {
			slog.ErrorContext(ctx, "schedules: fail a run out of retries", "schedule", p.ID, "err", ferr)
		}
	}
	return err
}

// healSchedules queues again the runs of queued schedules that have none (adminapi.HealSchedules); a failure is
// logged, the next start tries again.
func (a *App) healSchedules(ctx context.Context) {
	n, err := adminapi.HealSchedules(ctx, a.scheduleDeps())
	if err != nil {
		slog.Error("schedules: queue lost runs", "err", err)
	}
	if n > 0 {
		slog.Warn("schedules: queued again runs that had no job", "rows", n)
	}
}

// runBackground starts what only the server runs: a variant scan, the runs of schedules that lost theirs, the jobs, the
// early runs of the bucket deletes and the polls of the change log (what another copy or a CLI command changed reaches
// the in-memory caches). stop ends them and waits for them.
func (a *App) runBackground(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	a.enqueueScan(ctx)
	a.healSchedules(ctx)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		a.runQueuedDeletes(ctx)
	}()
	go func() {
		defer wg.Done()
		if err := a.jobs.Run(ctx); err != nil {
			slog.Error("background jobs", "err", err)
		}
	}()
	go func() {
		defer wg.Done()
		a.followChanges(ctx)
	}()
	return func() {
		cancel()
		wg.Wait()
	}
}

// backupJob takes the daily backup, then prunes the old ones.
func (a *App) backupJob(ctx context.Context, _ jobs.Job) error {
	file, err := backup.Create(ctx, a.db.DB, a.backupsDir(), backup.Daily, a.now())
	if err != nil {
		return err
	}
	slog.Info("daily backup", "file", file)
	if err := a.prune(file); err != nil {
		slog.Warn("prune backups", "err", err)
	}
	return nil
}

// enqueueVariants queues the variants of the site's file pid, unless it has them all, and the upload of those that are
// on disk only (a file restored before they were uploaded).
func (a *App) enqueueVariants(ctx context.Context, siteID int64, pid string) error {
	return errors.Join(a.enqueueBuild(ctx, siteID, pid), a.enqueueLeftUpload(ctx, siteID, pid))
}

// enqueueLeftUpload queues the upload of the variants of the site's file pid that are on disk only, if there are any.
func (a *App) enqueueLeftUpload(ctx context.Context, siteID int64, pid string) error {
	if a.mediaBase == "" {
		return nil
	}
	ps, err := a.filePresets(ctx, siteID)
	if err != nil || !a.media.NeedsUpload(ctx, siteID, pid, ps) {
		return err
	}
	return a.enqueueUpload(ctx, siteID, pid)
}

// enqueueBuild queues the variants of the site's file pid, unless it has them all.
func (a *App) enqueueBuild(ctx context.Context, siteID int64, pid string) error {
	if !a.media.NeedsVariants(ctx, siteID, pid, a.buildPresets(ctx, siteID)) {
		return nil
	}
	return a.jobs.Enqueue(ctx, a.db, jobVariants, siteID, variantsPayload{PID: pid}, pid)
}

// enqueueScan queues a variant scan; a failure is logged.
func (a *App) enqueueScan(ctx context.Context) {
	if err := a.jobs.Enqueue(ctx, a.db, jobVariantsScan, 0, nil, scanKey); err != nil {
		slog.Error("media: queue a variant scan", "err", err)
	}
}

// variantsJob is jobVariants: it builds the missing variants of one file.
func (a *App) variantsJob(ctx context.Context, j jobs.Job) error {
	pid, err := payloadPID(j)
	if err != nil {
		return err
	}
	return a.media.BuildVariants(ctx, j.SiteID, pid, a.buildPresets(ctx, j.SiteID))
}

// payloadPID is the file of a run whose payload is a variantsPayload.
func payloadPID(j jobs.Job) (string, error) {
	var p variantsPayload
	if err := json.Unmarshal(j.Payload, &p); err != nil || p.PID == "" {
		return "", fmt.Errorf("payload %s: want {\"pid\": \"…\"}", j.Payload)
	}
	return p.PID, nil
}

// scanVariants is jobVariantsScan: it queues jobVariants for every live image that lacks a variant, and jobVariantUpload
// for every one with variants to upload.
func (a *App) scanVariants(ctx context.Context, _ jobs.Job) error {
	err := a.media.ScanVariants(ctx, a.buildPresets, func(siteID int64, pid string) error {
		return a.jobs.Enqueue(ctx, a.db, jobVariants, siteID, variantsPayload{PID: pid}, pid)
	})
	return errors.Join(err, a.scanUploads(ctx))
}

// scanUploads queues jobVariantUpload for every file with variants to upload.
func (a *App) scanUploads(ctx context.Context) error {
	return a.media.ScanUploads(ctx, a.filePresets, func(siteID int64, pid string) error { return a.enqueueUpload(ctx, siteID, pid) })
}

// enqueueUpload queues the upload of the variants of the site's file pid.
func (a *App) enqueueUpload(ctx context.Context, siteID int64, pid string) error {
	return a.jobs.Enqueue(ctx, a.db, jobVariantUpload, siteID, variantsPayload{PID: pid}, pid)
}

// variantsBuilt queues the upload of variants just built; a failure is logged, the next scan finds them.
func (a *App) variantsBuilt(siteID int64, pid string) {
	if err := a.enqueueUpload(context.Background(), siteID, pid); err != nil {
		slog.Error("media: queue a variant upload", "pid", pid, "err", err)
	}
}

// variantUploadJob is jobVariantUpload: it uploads the variants of one file. When it uploaded any, the pages that show
// the file are dropped once, and so are the fragments: from now on they link to the bucket. It announces no change of
// the file, which would queue builds.
func (a *App) variantUploadJob(ctx context.Context, j jobs.Job) error {
	pid, err := payloadPID(j)
	if err != nil {
		return err
	}
	s, err := a.sites.ByID(ctx, j.SiteID)
	if errors.Is(err, site.ErrNotFound) {
		return nil // deleted meanwhile
	}
	if err != nil {
		return err
	}
	n, err := a.media.UploadVariants(ctx, s.ID, pid, a.presetsFor(s.Themes()))
	if n > 0 {
		a.dropMediaPages(s.ID, pid)
	}
	return err
}

// deletesQueued tells runQueuedDeletes that bucket deletes were queued. It neither blocks nor reads the database.
func (a *App) deletesQueued() {
	select {
	case a.deletesWake <- struct{}{}:
	default:
	}
}

// runQueuedDeletes runs jobStorageDeletes deletesDelay after deletes were queued, until ctx is done. What it misses
// (the job was running) waits for the job's next slot.
func (a *App) runQueuedDeletes(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.deletesWake:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(a.deletesDelay):
		}
		// What was queued until now is part of this run.
		select {
		case <-a.deletesWake:
		default:
		}
		if err := a.jobs.RunNow(ctx, jobStorageDeletes); err != nil && !errors.Is(err, jobs.ErrRunning) && ctx.Err() == nil {
			slog.Error("media: run the bucket deletes", "err", err)
		}
	}
}

// storageDeletesJob is jobStorageDeletes: it fails with the bucket's reason, and so runs again, while keys are left.
func (a *App) storageDeletesJob(ctx context.Context, _ jobs.Job) error {
	_, err := a.media.DrainDeletes(ctx)
	return err
}

// purgeMedia removes the trash older than media.TrashDays (rows, originals, variants), hides what is still public of the
// rest (media.Store.HideTrashed; a file that could not be hidden is logged), then drops what the variant and theme image
// caches keep that nothing names any more, then queues the uploads of the variants that are left on disk. The
// next run tries again what failed.
func (a *App) purgeMedia(ctx context.Context) error {
	var errs []error
	cutoff := a.now().Add(-media.TrashDays * 24 * time.Hour)
	if n, err := a.media.PurgeTrash(ctx, cutoff); err != nil {
		errs = append(errs, fmt.Errorf("trash: %w", err))
	} else if n > 0 {
		slog.Info("media purge: trash", "files", n)
	}
	hctx, cancel := context.WithTimeout(ctx, a.hideTimeout)
	if _, err := a.media.HideTrashed(hctx); err != nil {
		errs = append(errs, err)
	}
	cancel()
	if err := a.media.PurgeCache(ctx, a.filePresets); err != nil {
		errs = append(errs, fmt.Errorf("variants: %w", err))
	}
	if err := a.scanUploads(ctx); err != nil {
		errs = append(errs, fmt.Errorf("uploads: %w", err))
	}
	a.purgeThemeImages(ctx)
	return errors.Join(errs...)
}

// purgeContentTrash erases, in every collection, what was moved to the trash more than module.TrashDays ago, with its
// history, and announces content.deleted for each entry erased (the media index drops its uses). A collection that
// fails does not stop the others; the next run tries it again.
func (a *App) purgeContentTrash(ctx context.Context) error {
	cutoff := a.now().Add(-module.TrashDays * 24 * time.Hour)
	var errs []error
	for _, c := range a.collections {
		gone, err := c.def.Impl.PurgeTrashBefore(ctx, cutoff)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", c.def.Type, err))
		}
		for _, e := range gone {
			a.events.Publish(ctx, events.Event{Name: events.ContentDeleted, SiteID: e.SiteID, Type: c.def.Type, Doc: e.DocID, Entry: e.ID, Locale: e.Locale})
		}
		if len(gone) > 0 {
			slog.Info("content trash purge", "type", c.def.Type, "entries", len(gone))
		}
	}
	return errors.Join(errs...)
}

// filePresets gives every preset of a site's themes (site.Site.Themes), icons included, as the site is now. A site
// that is gone has none (its files' variants go); another failure is an error, so the purge leaves those variants
// alone.
func (a *App) filePresets(ctx context.Context, siteID int64) (map[string]theme.Preset, error) {
	s, err := a.sites.ByID(ctx, siteID)
	if errors.Is(err, site.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return a.presetsFor(s.Themes()), nil
}
