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

// These commands hold the data dir lock shared, so they run beside a server; media.RestoreFromTar, DropLocal and Sweep
// say why that is safe. Ctrl-C ends their work, not the process, so what was done is printed.

// mediaRestore runs "media restore --from TAR|-" on the configured storage: a line for each file whose original is still
// missing or wrong, then the counts. Any such file is an error.
func (a *App) mediaRestore(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("media restore", flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	from := flags.String("from", "", "a tar with the files, or - for stdin")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("media restore: unexpected arguments %q", flags.Args())
	}
	if *from == "" {
		return errors.New("media restore: --from TAR or --from - is required")
	}
	body := a.stdin
	if *from != "-" {
		f, err := os.Open(*from)
		if err != nil {
			return fmt.Errorf("media restore: %w", err)
		}
		defer f.Close()
		body = f
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	context.AfterFunc(ctx, stop) // a second Ctrl-C ends a read of stdin that waits
	restored, missing, err := a.media.RestoreFromTar(ctx, body)
	for _, p := range missing {
		fmt.Fprintf(a.stdout, "%s  %s: %s\n", p.PID, p.Key, p.Problem)
	}
	fmt.Fprintf(a.stdout, "media restore: %d files put back, %d still missing or wrong\n", restored, len(missing))
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return fmt.Errorf("media restore: interrupted; what was put back stays: %w", ctx.Err())
	}
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		return fmt.Errorf("media restore: %d files are still missing or wrong", len(missing))
	}
	return nil
}

// yesFlag parses the arguments of the command cmd, which takes --yes only.
func (a *App) yesFlag(cmd, usage string, args []string) (bool, error) {
	flags := flag.NewFlagSet(cmd, flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	yes := flags.Bool("yes", false, usage)
	if err := flags.Parse(args); err != nil {
		return false, err
	}
	if flags.NArg() > 0 {
		return false, fmt.Errorf("%s: unexpected arguments %q", cmd, flags.Args())
	}
	return *yes, nil
}

// mediaDropLocal runs "media drop-local [--yes]": the local originals that the bucket holds too are deleted, the other
// local files are listed and kept. With storage local they are the only ones, so it refuses.
func (a *App) mediaDropLocal(ctx context.Context, args []string) error {
	yes, err := a.yesFlag("media drop-local", "delete them, else only list", args)
	if err != nil {
		return err
	}
	if a.cfg.Storage != "s3" {
		return errors.New("media drop-local: the storage is local, its files are in use")
	}
	bucket, err := a.s3Driver("media drop-local")
	if err != nil {
		return err
	}
	dir := localMediaDir(a.cfg)
	fmt.Fprintf(a.stdout, "local: %s\ns3: %s\n", dir, s3Place(a.cfg.S3))
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := media.DropLocal(ctx, a.db, storage.NewLocalFiles(dir), bucket, yes, a.stdout); err != nil {
		return err
	}
	if !yes {
		fmt.Fprintln(a.stdout, "nothing was deleted; --yes deletes them")
	}
	return nil
}

// mediaSweep runs "media sweep [--yes]": the objects under the bucket's prefix that nothing names and that are older
// than a day are listed, and deleted with --yes. It needs the S3 settings whatever the storage is.
func (a *App) mediaSweep(ctx context.Context, args []string) error {
	yes, err := a.yesFlag("media sweep", "delete them, else only list", args)
	if err != nil {
		return err
	}
	if strings.Trim(a.cfg.S3.Prefix, "/") == "" {
		return fmt.Errorf("media sweep: set s3.prefix first: %w", storage.ErrNoPrefix)
	}
	bucket, err := a.s3Driver("media sweep")
	if err != nil {
		return err
	}
	lister, ok := bucket.(storage.Lister)
	if !ok {
		return fmt.Errorf("media sweep: %T has no listing", bucket)
	}
	var local storage.Driver
	if a.cfg.Storage != "s3" {
		local = storage.NewLocal(localMediaDir(a.cfg))
	}
	fmt.Fprintf(a.stdout, "s3: %s\n", s3Place(a.cfg.S3))
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	return media.Sweep(ctx, a.db, lister, bucket, local, media.SweepOptions{Yes: yes, Now: a.now(), Out: a.stdout})
}
