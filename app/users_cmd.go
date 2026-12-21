package app

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"openholm.com/core/auth"
	"openholm.com/core/site"
)

// userFlags parses the flags of a user command.
func (a *App) userFlags(name string, args []string, define func(*flag.FlagSet)) error {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(a.stderr)
	define(flags)
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("%s: unexpected arguments %q", name, flags.Args())
	}
	return nil
}

// readPassword reads one line from stdin; the newline is not part of the password.
func (a *App) readPassword() (string, error) {
	// Bounded: a longer line is refused as too long, not buffered.
	line, err := bufio.NewReader(io.LimitReader(a.stdin, 4096)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read password: %w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func (a *App) userCreate(ctx context.Context, args []string) error {
	var email, name string
	var owner bool
	if err := a.userFlags("user create", args, func(f *flag.FlagSet) {
		f.StringVar(&email, "email", "", "email address")
		f.StringVar(&name, "name", "", "display name")
		f.BoolVar(&owner, "owner", false, "make the user an owner")
	}); err != nil {
		return err
	}
	if auth.NormalizeEmail(email) == "" {
		return errors.New("user create: --email is required")
	}
	pw, err := a.readPassword()
	if err != nil {
		return err
	}
	if err := auth.CheckPasswordRules(pw); err != nil {
		return fmt.Errorf("password: %w", err)
	}
	u, err := a.auth.CreateUser(ctx, email, name, pw, owner)
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "user %d created\n", u.ID)
	return nil
}

// userByEmailFlag resolves the --email of a user command.
func (a *App) userByEmail(ctx context.Context, cmd, email string) (auth.User, error) {
	if auth.NormalizeEmail(email) == "" {
		return auth.User{}, fmt.Errorf("%s: --email is required", cmd)
	}
	u, err := a.auth.UserByEmail(ctx, email)
	if errors.Is(err, auth.ErrNotFound) {
		return auth.User{}, fmt.Errorf("%s: no user %q", cmd, auth.NormalizeEmail(email))
	}
	return u, err
}

func (a *App) userResetPassword(ctx context.Context, args []string) error {
	var email string
	if err := a.userFlags("user reset-password", args, func(f *flag.FlagSet) {
		f.StringVar(&email, "email", "", "email address")
	}); err != nil {
		return err
	}
	if a.cfg.AdminHost == "" {
		return errors.New("admin host not set")
	}
	u, err := a.userByEmail(ctx, "user reset-password", email)
	if err != nil {
		return err
	}
	tok, err := a.auth.NewResetToken(ctx, u.ID)
	if err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, site.AdminURL(a.cfg.AdminHost, "/reset?token="+tok))
	return nil
}

func (a *App) userList(ctx context.Context, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("user list: unexpected arguments %q", args)
	}
	users, err := a.auth.ListUsers(ctx)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(a.stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "id\temail\tname\towner\tdisabled")
	for _, u := range users {
		owner, disabled := "no", "-"
		if u.IsOwner {
			owner = "yes"
		}
		if u.DisabledAt != nil {
			disabled = u.DisabledAt.Format("2006-01-02 15:04")
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", u.ID, u.Email, u.Name, owner, disabled)
	}
	return tw.Flush()
}

func (a *App) userOwner(ctx context.Context, args []string) error {
	var email string
	var on, off bool
	if err := a.userFlags("user owner", args, func(f *flag.FlagSet) {
		f.StringVar(&email, "email", "", "email address")
		f.BoolVar(&on, "on", false, "make the user an owner")
		f.BoolVar(&off, "off", false, "clear the owner flag")
	}); err != nil {
		return err
	}
	if on == off {
		return errors.New("user owner: pass exactly one of --on and --off")
	}
	u, err := a.userByEmail(ctx, "user owner", email)
	if err != nil {
		return err
	}
	if err := a.auth.SetOwner(ctx, u.ID, on); err != nil {
		if errors.Is(err, auth.ErrLastOwner) {
			return fmt.Errorf("user owner: %w", err)
		}
		return err
	}
	if on {
		fmt.Fprintf(a.stdout, "user %d is an owner\n", u.ID)
	} else {
		fmt.Fprintf(a.stdout, "user %d is not an owner\n", u.ID)
	}
	return nil
}
