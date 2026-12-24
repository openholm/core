package adminapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"openholm.com/core/auth"
	"openholm.com/core/notify"
	"openholm.com/core/site"
)

// syncBuf is a log sink safe for the detached forgot goroutine.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// captureLogs sends slog output to the returned buffer for the rest of the test.
func captureLogs(t *testing.T) *syncBuf {
	t.Helper()
	buf := &syncBuf{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

// wantMailFailureLogged checks that a failed send was logged, and that the log holds no link or token.
func wantMailFailureLogged(t *testing.T, logs *syncBuf) {
	t.Helper()
	out := logs.String()
	if !strings.Contains(out, "mail not sent") {
		t.Errorf("failed send not logged: %q", out)
	}
	if strings.Contains(out, "token=") || strings.Contains(out, "/reset") || strings.Contains(out, "/invite") {
		t.Errorf("log holds a link: %q", out)
	}
}

func TestInviteMailNamesTheInviterByEmailWhenNoName(t *testing.T) {
	m := inviteMail(auth.User{Email: "boss@site.test"}, site.Site{Name: "Docs"}, auth.Role{Name: "Editor"}, "new@site.test", "https://admin.x/invite?token=t", "")
	if !strings.HasPrefix(m.Text, "boss@site.test invited you to Docs as Editor.") {
		t.Errorf("text = %q", m.Text)
	}
}

func TestInviteMailSubject(t *testing.T) {
	invite := func(name string) notify.Mail {
		return inviteMail(auth.User{Email: "boss@site.test"}, site.Site{Name: "Docs"}, auth.Role{Name: "Editor"}, "new@site.test", "https://admin.x/invite?token=t", name)
	}
	// With no product name set the subject is what it always was.
	if got, want := invite("").Subject, "You are invited to Docs on openholm"; got != want {
		t.Errorf("subject = %q, want %q", got, want)
	}
	m := invite("Acme Studio")
	if got, want := m.Subject, "You are invited to Docs on Acme Studio"; got != want {
		t.Errorf("subject = %q, want %q", got, want)
	}
	// The body never names the product, with or without a name.
	for _, name := range []string{"", "Acme Studio"} {
		if body := invite(name).Text; strings.Contains(strings.ToLower(body), "openholm") {
			t.Errorf("body names the product: %q", body)
		}
	}
}

// The invite sent through the People screen takes the installation's name from its branding.
func TestInviteMailProductName(t *testing.T) {
	m := &fakeMailer{}
	e := envWithMail(t, m)
	s1 := e.site("one.localhost")
	e.user("owner@site.test", true)
	c := e.signIn("owner@site.test", goodPw)
	role := e.roleID("editor")
	e.do("POST", peoplePath(s1, ""), map[string]any{"email": "a@site.test", "roleId": role}, withCookie(c))
	e.saveBrand(map[string]any{"name": "Acme Studio"})
	e.do("POST", peoplePath(s1, ""), map[string]any{"email": "b@site.test", "roleId": role}, withCookie(c))
	got := m.mails()
	if len(got) != 2 || got[0].Subject != "You are invited to "+s1.Name+" on openholm" || got[1].Subject != "You are invited to "+s1.Name+" on Acme Studio" {
		t.Errorf("subjects = %+v", got)
	}
}

// fakeMailer records what it is asked to send; with err set every Send fails.
type fakeMailer struct {
	mu   sync.Mutex
	off  bool
	err  error
	sent []notify.Mail
}

func (f *fakeMailer) Configured() bool { return !f.off }

func (f *fakeMailer) Send(_ context.Context, m notify.Mail) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, m)
	return nil
}

func (f *fakeMailer) mails() []notify.Mail {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]notify.Mail(nil), f.sent...)
}

func envWithMail(t *testing.T, m *fakeMailer) *env {
	t.Helper()
	var jobs sync.WaitGroup
	e := newEnvWith(t, "admin.x", testPerms, func(d *Deps) { d.Mailer = m; d.forgotJobs = &jobs })
	e.forgotJobs = &jobs
	return e
}

// forgot asks for a reset mail and waits until the detached send has finished.
func forgot(e *env, email string) int {
	e.t.Helper()
	rec := e.do("POST", "/auth/forgot", map[string]string{"email": email})
	e.forgotJobs.Wait()
	return rec.Code
}

func TestForgotSendsResetMail(t *testing.T) {
	m := &fakeMailer{}
	e := envWithMail(t, m)
	e.user("alex@site.test", true)

	if code := forgot(e, " Alex@Site.TEST "); code != 204 {
		t.Fatalf("forgot = %d, want 204", code)
	}
	got := m.mails()
	if len(got) != 1 {
		t.Fatalf("mails = %d, want 1", len(got))
	}
	if len(got[0].To) != 1 || got[0].To[0] != "alex@site.test" || got[0].Subject != "Reset your Openholm password" {
		t.Errorf("mail = %+v", got[0])
	}
	_, tok, ok := strings.Cut(got[0].Text, "https://admin.x/reset?token=")
	if !ok {
		t.Fatalf("no reset link in %q", got[0].Text)
	}
	tok, _, _ = strings.Cut(tok, "\n")
	if _, err := e.auth.UseReset(context.Background(), tok, "a brand new password"); err != nil {
		t.Errorf("mailed link does not work: %v", err)
	}
}

func TestForgotUnknownSame(t *testing.T) {
	m := &fakeMailer{}
	e := envWithMail(t, m)
	e.user("alex@site.test", true)
	gone := e.user("gone@site.test", false)
	if err := e.auth.SetDisabled(context.Background(), gone.ID, true); err != nil {
		t.Fatal(err)
	}

	for _, email := range []string{"nobody@site.test", "gone@site.test", "not an address"} {
		rec := e.do("POST", "/auth/forgot", map[string]string{"email": email})
		e.forgotJobs.Wait()
		if rec.Code != 204 || rec.Body.Len() != 0 {
			t.Errorf("forgot %q = %d %q, want an empty 204", email, rec.Code, rec.Body)
		}
	}
	if n := len(m.mails()); n != 0 {
		t.Errorf("mails = %d, want 0", n)
	}
}

func TestForgotMailFailureSameAnswer(t *testing.T) {
	logs := captureLogs(t)
	m := &fakeMailer{err: errors.New("smtp down")}
	e := envWithMail(t, m)
	e.user("alex@site.test", true)
	if code := forgot(e, "alex@site.test"); code != 204 {
		t.Errorf("forgot = %d, want 204", code)
	}
	wantMailFailureLogged(t, logs)
}

func TestForgotThrottled(t *testing.T) {
	m := &fakeMailer{}
	e := envWithMail(t, m)
	e.user("alex@site.test", true)

	for i := 1; i <= 6; i++ {
		if code := forgot(e, "alex@site.test"); code != 204 {
			t.Fatalf("request %d = %d, want 204", i, code)
		}
		want := min(i, 4)
		if n := len(m.mails()); n != want {
			t.Fatalf("after request %d: mails = %d, want %d", i, n, want)
		}
	}

	// The IP alone is enough: other addresses from it are cut off too, another IP is not.
	e.user("kate@site.test", false)
	forgot(e, "kate@site.test")
	if n := len(m.mails()); n != 4 {
		t.Errorf("kate from the throttled IP got mail: mails = %d", n)
	}
	rec := e.do("POST", "/auth/forgot", map[string]string{"email": "kate@site.test"}, withHeader("X-Forwarded-For", "203.0.113.9"))
	e.forgotJobs.Wait()
	if rec.Code != 204 || len(m.mails()) != 5 {
		t.Errorf("other IP = %d, mails = %d, want 204 and 5", rec.Code, len(m.mails()))
	}
}

func TestForgotNoSMTP(t *testing.T) {
	for name, e := range map[string]*env{
		"no mailer":    newEnv(t, "admin.x"),
		"unconfigured": envWithMail(t, &fakeMailer{off: true}),
	} {
		wantProblem(t, e.do("POST", "/auth/forgot", map[string]string{"email": "alex@site.test"}), 404, "mail_off")
		var st struct {
			Mail bool `json:"mail"`
		}
		decode(t, e.do("GET", "/auth/state", nil), &st)
		if st.Mail {
			t.Errorf("%s: state says mail is on", name)
		}
	}

	e := envWithMail(t, &fakeMailer{})
	var st struct {
		Mail bool `json:"mail"`
	}
	decode(t, e.do("GET", "/auth/state", nil), &st)
	if !st.Mail {
		t.Error("state says mail is off")
	}
}

// blockingMailer holds every Send until release is closed.
type blockingMailer struct {
	fakeMailer
	started chan struct{}
	release chan struct{}
}

func (b *blockingMailer) Send(ctx context.Context, m notify.Mail) error {
	close(b.started)
	<-b.release
	return b.fakeMailer.Send(ctx, m)
}

func TestForgotAnswersBeforeMailIsSent(t *testing.T) {
	b := &blockingMailer{started: make(chan struct{}), release: make(chan struct{})}
	var jobs sync.WaitGroup
	e := newEnvWith(t, "admin.x", testPerms, func(d *Deps) { d.Mailer = b; d.forgotJobs = &jobs })
	e.user("alex@site.test", true)

	// The answer comes while Send is still blocked.
	rec := e.do("POST", "/auth/forgot", map[string]string{"email": "alex@site.test"})
	if rec.Code != 204 {
		t.Fatalf("forgot = %d, want 204", rec.Code)
	}
	<-b.started
	if n := len(b.mails()); n != 0 {
		t.Errorf("mails before release = %d, want 0", n)
	}
	close(b.release)
	jobs.Wait()
	if n := len(b.mails()); n != 1 {
		t.Errorf("mails after release = %d, want 1", n)
	}
}

func TestForgotThrottleApartFromSignIn(t *testing.T) {
	m := &fakeMailer{}
	e := envWithMail(t, m)
	e.user("alex@site.test", true)

	// Four failed sign-ins do not block the reset mail.
	for i := 0; i < 4; i++ {
		rec := e.do("POST", "/auth/sign-in", map[string]string{"email": "alex@site.test", "password": "wrong password"})
		if rec.Code != 401 {
			t.Fatalf("bad sign-in %d = %d, want 401", i+1, rec.Code)
		}
	}
	if forgot(e, "alex@site.test") != 204 || len(m.mails()) != 1 {
		t.Fatalf("after failed sign-ins: mails = %d, want 1", len(m.mails()))
	}

	// Five reset requests (the last ones unmailed) do not slow sign-in for the address.
	e2 := envWithMail(t, &fakeMailer{})
	e2.user("alex@site.test", true)
	for i := 0; i < 6; i++ {
		forgot(e2, "alex@site.test")
	}
	e2.signIn("alex@site.test", goodPw)
}

func TestResetMailProductName(t *testing.T) {
	m := &fakeMailer{}
	e := envWithMail(t, m)
	e.user("owner@site.test", true)
	e.user("kate@site.test", false)

	// Unset: today's wording.
	forgot(e, "kate@site.test")
	got := m.mails()[0]
	if got.Subject != "Reset your Openholm password" || !strings.Contains(got.Text, "for your Openholm account.") {
		t.Errorf("unset mail = %q / %q", got.Subject, got.Text)
	}

	e.saveBrand(map[string]any{"name": "Acme Studio"})
	forgot(e, "kate@site.test")
	got = m.mails()[1]
	if got.Subject != "Reset your Acme Studio password" || !strings.Contains(got.Text, "for your Acme Studio account.") ||
		strings.Contains(got.Text, "Openholm") {
		t.Errorf("named mail = %q / %q", got.Subject, got.Text)
	}

	// An owner's reset names the installation the same way.
	ctx := context.Background()
	u, err := e.auth.UserByEmail(ctx, "kate@site.test")
	if err != nil {
		t.Fatal(err)
	}
	d := Deps{Auth: e.auth, Settings: e.settings, Mailer: m, AdminHost: "admin.x"}
	if _, mailed, err := resetMail(ctx, d, u, true); err != nil || !mailed {
		t.Fatalf("owner reset: mailed %v, err %v", mailed, err)
	}
	got = m.mails()[2]
	if !strings.Contains(got.Text, "An owner of the Acme Studio installation at admin.x started") || strings.Contains(got.Text, "Openholm") {
		t.Errorf("owner reset text = %q", got.Text)
	}
}
