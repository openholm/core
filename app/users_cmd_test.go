package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"openholm.com/core/auth"
)

func runCmd(a *App, stdin string, args ...string) error {
	a.stdin = strings.NewReader(stdin)
	return a.RunCommand(context.Background(), args)
}

func TestUserCreateFromStdin(t *testing.T) {
	a, out, _ := newApp(t)
	if err := runCmd(a, "correct horse battery\n", "user", "create", "--email", " Alex@Site.TEST ", "--name", "Alex", "--owner"); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.HasPrefix(got, "user 1 created\n") {
		t.Errorf("output = %q", got)
	}
	u, err := a.auth.Authenticate(context.Background(), "alex@site.test", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !u.IsOwner || u.Name != "Alex" {
		t.Errorf("user = %+v", u)
	}
}

func TestUserCreateWeakPassword(t *testing.T) {
	a, out, _ := newApp(t)
	err := runCmd(a, "short\n", "user", "create", "--email", "a@b.c")
	if err == nil || !strings.HasPrefix(err.Error(), "password: ") {
		t.Fatalf("err = %v", err)
	}
	if !errors.Is(err, auth.ErrWeakPassword) {
		t.Errorf("err = %v, want ErrWeakPassword", err)
	}
	if err := runCmd(a, "", "user", "create", "--email", "a@b.c"); err == nil || !strings.HasPrefix(err.Error(), "password: ") {
		t.Errorf("empty stdin: %v", err)
	}
	if n, _ := a.auth.CountUsers(context.Background()); n != 0 || out.Len() != 0 {
		t.Errorf("users = %d, output = %q", n, out.String())
	}
}

func TestUserResetPasswordPrintsLink(t *testing.T) {
	a, out, _ := newAppAdmin(t, "admin.x")
	if err := runCmd(a, "correct horse battery\n", "user", "create", "--email", "a@b.c"); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runCmd(a, "", "user", "reset-password", "--email", "A@b.c"); err != nil {
		t.Fatal(err)
	}
	link := strings.TrimSpace(out.String())
	tok, ok := strings.CutPrefix(link, "https://admin.x/reset?token=")
	if !ok || tok == "" {
		t.Fatalf("link = %q", link)
	}
	if _, err := a.auth.UseReset(context.Background(), tok, "another long password"); err != nil {
		t.Errorf("link token does not work: %v", err)
	}
}

func TestUserResetPasswordLocalhostIsHTTP(t *testing.T) {
	a, out, _ := newAppAdmin(t, "site.localhost")
	runCmd(a, "correct horse battery\n", "user", "create", "--email", "a@b.c")
	out.Reset()
	if err := runCmd(a, "", "user", "reset-password", "--email", "a@b.c"); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "http://site.localhost/reset?token=") {
		t.Errorf("link = %q", out.String())
	}
}

func TestUserResetPasswordNeedsAdminHost(t *testing.T) {
	a, _, _ := newApp(t)
	runCmd(a, "correct horse battery\n", "user", "create", "--email", "a@b.c")
	err := runCmd(a, "", "user", "reset-password", "--email", "a@b.c")
	if err == nil || err.Error() != "admin host not set" {
		t.Errorf("err = %v", err)
	}
}

func TestUserOwnerLastOwner(t *testing.T) {
	a, out, _ := newApp(t)
	runCmd(a, "correct horse battery\n", "user", "create", "--email", "o@b.c", "--owner")
	if err := runCmd(a, "", "user", "owner", "--email", "o@b.c", "--off"); !errors.Is(err, auth.ErrLastOwner) {
		t.Fatalf("err = %v", err)
	}
	runCmd(a, "correct horse battery\n", "user", "create", "--email", "p@b.c")
	if err := runCmd(a, "", "user", "owner", "--email", "p@b.c", "--on"); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(a, "", "user", "owner", "--email", "o@b.c", "--off"); err != nil {
		t.Fatal(err)
	}
	if err := runCmd(a, "", "user", "owner", "--email", "o@b.c"); err == nil {
		t.Error("neither --on nor --off accepted")
	}
	out.Reset()
	if err := runCmd(a, "", "user", "list"); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[2], "p@b.c") || !strings.Contains(lines[2], "yes") || !strings.Contains(lines[1], "no") {
		t.Errorf("list = %q", out.String())
	}
}
