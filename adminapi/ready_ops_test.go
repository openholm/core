package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"openholm.com/core/module"
)

type fakeTelegramMsg struct {
	chatID string
	text   string
}

type fakeTelegram struct {
	mu   sync.Mutex
	off  bool
	err  error
	sent []fakeTelegramMsg
}

func (f *fakeTelegram) Configured() bool { return !f.off }

func (f *fakeTelegram) Send(_ context.Context, chatID, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, fakeTelegramMsg{chatID: chatID, text: text})
	return nil
}

func (f *fakeTelegram) messages() []fakeTelegramMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeTelegramMsg(nil), f.sent...)
}

type readyEnv struct {
	*collEnv
	mail *fakeMailer
	tg   *fakeTelegram
	now  time.Time
}

func newReadyEnv(t *testing.T, mailOn, tgOn bool) *readyEnv {
	t.Helper()
	r := &readyEnv{
		mail: &fakeMailer{off: !mailOn},
		tg:   &fakeTelegram{off: !tgOn},
		now:  time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC),
	}
	r.collEnv = newCollEnvFull(t, collPerms, nil, func(_ *bun.DB, d *Deps) {
		d.Mailer = r.mail
		d.Telegram = r.tg
		d.Now = func() time.Time { return r.now }
	})
	return r
}

func (r *readyEnv) readyURL(id string) string {
	return fmt.Sprintf("/sites/%d/collections/pages.page/entries/%s/ready-to-publish", r.s1.ID, id)
}

func TestReadyNoticePermissions(t *testing.T) {
	r := newReadyEnv(t, true, false)
	authorID := r.users["author"].ID
	editorID := r.users["editor"].ID

	r.fc.put(module.Entry{
		ID: "own-draft", SiteID: r.s1.ID, Locale: "en", Slug: "own", Status: "draft",
		Fields: json.RawMessage(`{"title":"Own draft"}`), CreatedBy: &authorID,
	})
	r.fc.put(module.Entry{
		ID: "other-draft", SiteID: r.s1.ID, Locale: "en", Slug: "other", Status: "draft",
		Fields: json.RawMessage(`{"title":"Other draft"}`), CreatedBy: &editorID,
	})
	r.fc.put(module.Entry{
		ID: "live-same", SiteID: r.s1.ID, Locale: "en", Slug: "live", Status: "published", Changed: false,
		Fields: json.RawMessage(`{"title":"Live page"}`), CreatedBy: &authorID,
	})
	r.fc.put(module.Entry{
		ID: "live-changed", SiteID: r.s1.ID, Locale: "en", Slug: "changed", Status: "published", Changed: true,
		Fields: json.RawMessage(`{"title":"Changed page"}`), CreatedBy: &authorID,
	})

	// Clerk has no view/edit permission.
	wantProblem(t, r.do("POST", r.readyURL("own-draft"), nil, withCookie(r.cookies["clerk"])), 403, "forbidden")
	// Author cannot notify for someone else's draft (only has edit.own).
	wantProblem(t, r.do("POST", r.readyURL("other-draft"), nil, withCookie(r.cookies["author"])), 403, "forbidden")
	// Users who can publish cannot call ready-to-publish.
	wantProblem(t, r.do("POST", r.readyURL("own-draft"), nil, withCookie(r.cookies["editor"])), 403, "forbidden")
	wantProblem(t, r.do("POST", r.readyURL("own-draft"), nil, withCookie(r.cookies["owner"])), 403, "forbidden")
	// Live entry with no draft changes is refused.
	wantProblem(t, r.do("POST", r.readyURL("live-same"), nil, withCookie(r.cookies["author"])), 422, "nothing_to_publish")

	// Author on own draft succeeds.
	rec := r.do("POST", r.readyURL("own-draft"), nil, withCookie(r.cookies["author"]))
	if rec.Code != 200 {
		t.Fatalf("author own draft = %d %s", rec.Code, rec.Body)
	}
	// Deleter (has pages.edit without pages.publish) on someone else's draft succeeds.
	rec = r.do("POST", r.readyURL("other-draft"), nil, withCookie(r.cookies["deleter"]))
	if rec.Code != 200 {
		t.Fatalf("deleter other draft = %d %s", rec.Code, rec.Body)
	}
	// Live entry with unpublished changes succeeds.
	rec = r.do("POST", r.readyURL("live-changed"), nil, withCookie(r.cookies["author"]))
	if rec.Code != 200 {
		t.Fatalf("author changed live = %d %s", rec.Code, rec.Body)
	}

	// Author restricted to uk cannot notify for en entry.
	if err := r.auth.SetSiteLocales(context.Background(), r.users["author"].ID, r.s1.ID, []string{"uk"}); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(10 * time.Minute)
	wantProblem(t, r.do("POST", r.readyURL("own-draft"), nil, withCookie(r.cookies["author"])), 403, "locale_scope")
}

func TestReadyNoticeChannelsAndContent(t *testing.T) {
	// Neither channel configured.
	rOff := newReadyEnv(t, false, false)
	authorID := rOff.users["author"].ID
	rOff.fc.put(module.Entry{
		ID: "e1", SiteID: rOff.s1.ID, Locale: "en", Slug: "about", Status: "draft",
		Fields: json.RawMessage(`{"title":"About us"}`), CreatedBy: &authorID,
	})
	wantProblem(t, rOff.do("POST", rOff.readyURL("e1"), nil, withCookie(rOff.cookies["author"])), 404, "notify_off")

	// Telegram bot configured, but no site chat id.
	rNoChat := newReadyEnv(t, false, true)
	aNoChat := rNoChat.users["author"].ID
	rNoChat.fc.put(module.Entry{
		ID: "e1", SiteID: rNoChat.s1.ID, Locale: "en", Slug: "about", Status: "draft",
		Fields: json.RawMessage(`{"title":"About us"}`), CreatedBy: &aNoChat,
	})
	wantProblem(t, rNoChat.do("POST", rNoChat.readyURL("e1"), nil, withCookie(rNoChat.cookies["author"])), 404, "notify_off")

	// Both mail and Telegram configured; multi-locale site; extra publishers (one disabled, one scoped to uk only).
	r := newReadyEnv(t, true, true)
	ctx := context.Background()
	if err := r.sites.AddLocale(ctx, r.s1.ID, "uk"); err != nil {
		t.Fatal(err)
	}
	if err := r.auth.SetName(ctx, r.users["author"].ID, "Jane Writer"); err != nil {
		t.Fatal(err)
	}
	general := fmt.Sprintf(`{"name":%q,"telegramChatId":"-100999"}`, r.s1.Name)
	if err := r.settings.Put(ctx, r.s1.ID, "general", json.RawMessage(general), 0); err != nil {
		t.Fatal(err)
	}
	// Disabled editor should not receive email.
	disabledPub := r.user("disabled-pub@site.test", false)
	edRole := r.roleIDByName("Editor")
	if err := r.auth.SetSiteRole(ctx, disabledPub.ID, r.s1.ID, &edRole); err != nil {
		t.Fatal(err)
	}
	if err := r.auth.SetDisabled(ctx, disabledPub.ID, true); err != nil {
		t.Fatal(err)
	}
	// Editor limited to uk should not receive email for en entry.
	ukPub := r.user("uk-pub@site.test", false)
	if err := r.auth.SetSiteMember(ctx, ukPub.ID, r.s1.ID, edRole, []string{"uk"}); err != nil {
		t.Fatal(err)
	}

	aID := r.users["author"].ID
	r.fc.put(module.Entry{
		ID: "e42", SiteID: r.s1.ID, Locale: "en", Slug: "about", Status: "draft",
		Fields: json.RawMessage(`{"title":"About our team"}`), CreatedBy: &aID,
	})

	rec := r.do("POST", r.readyURL("e42"), nil, withCookie(r.cookies["author"]))
	if rec.Code != 200 {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	var out ReadyNoticeOut
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Email != 2 || !out.Telegram {
		t.Fatalf("out = %+v, want {Email:2 Telegram:true}", out)
	}

	mails := r.mail.mails()
	if len(mails) != 1 {
		t.Fatalf("mails = %d, want 1", len(mails))
	}
	wantTo := []string{"owner@site.test", "editor@site.test"}
	if !slices.Equal(mails[0].To, wantTo) {
		t.Errorf("mail.To = %v, want %v", mails[0].To, wantTo)
	}
	wantLink := fmt.Sprintf("https://admin.example/c/pages.page/e42?site=%d", r.s1.ID)
	for _, want := range []string{"About our team", "Jane Writer", "Language: en", wantLink} {
		if !strings.Contains(mails[0].Text, want) {
			t.Errorf("mail.Text missing %q:\n%s", want, mails[0].Text)
		}
	}
	if !strings.Contains(mails[0].Subject, "About our team") {
		t.Errorf("mail.Subject = %q", mails[0].Subject)
	}

	msgs := r.tg.messages()
	if len(msgs) != 1 {
		t.Fatalf("telegram msgs = %d, want 1", len(msgs))
	}
	if msgs[0].chatID != "-100999" {
		t.Errorf("telegram chatID = %q, want -100999", msgs[0].chatID)
	}
	for _, want := range []string{"About our team", "Jane Writer", "Language: en", wantLink} {
		if !strings.Contains(msgs[0].text, want) {
			t.Errorf("telegram text missing %q:\n%s", want, msgs[0].text)
		}
	}
}

func TestReadyNoticeCooldownAndFailureReset(t *testing.T) {
	r := newReadyEnv(t, true, false)
	aID := r.users["author"].ID
	r.fc.put(module.Entry{
		ID: "e1", SiteID: r.s1.ID, Locale: "en", Slug: "about", Status: "draft",
		Fields: json.RawMessage(`{"title":"About"}`), CreatedBy: &aID,
	})

	// First send fails -> 502 and cooldown is cleared so immediate retry succeeds.
	r.mail.err = errors.New("smtp down")
	wantProblem(t, r.do("POST", r.readyURL("e1"), nil, withCookie(r.cookies["author"])), http.StatusBadGateway, "notify_failed")

	r.mail.err = nil
	if rec := r.do("POST", r.readyURL("e1"), nil, withCookie(r.cookies["author"])); rec.Code != 200 {
		t.Fatalf("retry after failure = %d %s", rec.Code, rec.Body)
	}
	if len(r.mail.mails()) != 1 {
		t.Fatalf("mails = %d, want 1", len(r.mail.mails()))
	}

	// Second click within cooldown -> 429 with Retry-After, no extra mail.
	rec := r.do("POST", r.readyURL("e1"), nil, withCookie(r.cookies["author"]))
	wantProblem(t, rec, http.StatusTooManyRequests, "throttled")
	if rec.Header().Get("Retry-After") == "" {
		t.Errorf("missing Retry-After header on 429")
	}
	if len(r.mail.mails()) != 1 {
		t.Errorf("mails after throttled click = %d, want 1", len(r.mail.mails()))
	}

	// After cooldown expires -> allowed again.
	r.now = r.now.Add(readyCooldown + time.Second)
	if rec := r.do("POST", r.readyURL("e1"), nil, withCookie(r.cookies["author"])); rec.Code != 200 {
		t.Fatalf("after cooldown = %d %s", rec.Code, rec.Body)
	}
	if len(r.mail.mails()) != 2 {
		t.Errorf("mails after cooldown = %d, want 2", len(r.mail.mails()))
	}
}
