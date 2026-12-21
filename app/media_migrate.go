package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"openholm.com/core/media"
	"openholm.com/core/media/storage"
)

// mediaMigrate runs "media migrate --to s3|local [--dry-run]": the originals go from one storage to the other. Both
// are made from the settings, whatever the configured storage is, so it runs before or after the setting changes.
func (a *App) mediaMigrate(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("media migrate", flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	to := flags.String("to", "", "s3 or local")
	dry := flags.Bool("dry-run", false, "say what would be copied, write nothing")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("media migrate: unexpected arguments %q", flags.Args())
	}
	if *to != "s3" && *to != "local" {
		return errors.New("media migrate: --to s3 or --to local is required")
	}
	// Without a prefix the keys would lie among whatever else the bucket holds.
	if strings.Trim(a.cfg.S3.Prefix, "/") == "" {
		return errors.New("media migrate: set s3.prefix first")
	}
	bucket, err := a.s3Driver("media migrate")
	if err != nil {
		return err
	}
	dir := localMediaDir(a.cfg)
	var src, dst storage.Driver = storage.NewLocal(dir), bucket
	if *to == "local" {
		src, dst = dst, src
	}
	fmt.Fprintf(a.stdout, "local: %s\ns3: %s\n", dir, s3Place(a.cfg.S3))
	// Ctrl-C ends the migration, not the process, so what was done is printed.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	return media.Migrate(ctx, a.db, src, dst, media.MigrateOptions{ToS3: *to == "s3", DryRun: *dry, Out: a.stdout})
}

// mediaVerify runs "media verify [--quick]" on the configured storage: a line for each file whose original is missing
// or is not what its row says, then the counts. Any problem is an error.
func (a *App) mediaVerify(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("media verify", flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	quick := flags.Bool("quick", false, "compare the sizes only, read no bytes")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("media verify: unexpected arguments %q", flags.Args())
	}
	// Ctrl-C ends the check, not the process, so what was found is printed.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	problems, checked, err := a.media.Verify(ctx, *quick)
	for _, p := range problems {
		fmt.Fprintf(a.stdout, "%s  %s: %s\n", p.PID, p.Key, p.Problem)
	}
	fmt.Fprintf(a.stdout, "media verify: %d files checked, %d problems\n", checked, len(problems))
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return fmt.Errorf("media verify: interrupted before the last file: %w", ctx.Err())
	}
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		return fmt.Errorf("media verify: %d of %d files have a problem", len(problems), checked)
	}
	return nil
}
