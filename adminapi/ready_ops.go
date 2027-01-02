package adminapi

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"openholm.com/core/notify"
	"openholm.com/core/site"
)

// readyCooldown is the minimum wait between ready-to-publish notices for the same entry.
const readyCooldown = 5 * time.Minute

// readyTelegramMax keeps a Telegram notice under Telegram's 4096 UTF-16 code-unit limit.
const readyTelegramMax = 4000

// ReadyNoticeOut reports which channels delivered the ready-to-publish notice.
type ReadyNoticeOut struct {
	Email    int  `json:"email" doc:"How many publishers were e-mailed"`
	Telegram bool `json:"telegram" doc:"Whether a notice was sent to the site's Telegram chat"`
}

type readyNoticeResp struct{ Body ReadyNoticeOut }

// telegramOn reports whether the installation has a configured Telegram bot.
func (d Deps) telegramOn() bool { return d.Telegram != nil && d.Telegram.Configured() }

func registerReadyOps(api huma.API, d Deps, base string) {
	acc := Access{SiteMember: true}
	tags := []string{"collections"}

	Register(api, acc, huma.Operation{
		OperationID: "entries-ready-to-publish", Method: http.MethodPost, Path: base + "/{id}/ready-to-publish", Tags: tags,
		Summary: "Notify members who can publish that this draft is ready; only for members who can edit it without publish permission",
	}, func(ctx context.Context, in *entryPath) (*readyNoticeResp, error) {
		c, err := newCollCall(ctx, d, in.Type)
		if err != nil {
			return nil, err
		}
		if err := c.needView(); err != nil {
			return nil, err
		}
		e, err := c.def.Impl.Get(ctx, c.site.ID, in.ID)
		if err != nil {
			return nil, c.entryErr(err)
		}
		if err := c.needEdit(e); err != nil {
			return nil, err
		}
		if err := c.needLocale(e.Locale); err != nil {
			return nil, err
		}
		if c.def.Perms.Publish == "" {
			return nil, problem(http.StatusNotFound, "not_found", "this type has no publishing")
		}
		canPub, err := c.can(c.def.Perms.Publish)
		if err != nil {
			return nil, err
		}
		if canPub {
			return nil, problem(http.StatusForbidden, "forbidden", "you can publish this entry yourself")
		}
		if e.Status == "published" && !e.Changed {
			return nil, problem(http.StatusUnprocessableEntity, "nothing_to_publish", "the entry has no unpublished changes")
		}

		general, err := siteGeneral(ctx, d, c.site.ID)
		if err != nil {
			return nil, fail(ctx, "site settings", err)
		}
		mailOn := d.mailOn()
		chatID := general.telegramChatID()
		tgOn := d.telegramOn() && chatID != ""
		if !mailOn && !tgOn {
			return nil, problem(http.StatusNotFound, "notify_off", "no notification channel is configured")
		}

		var emails []string
		if mailOn {
			pubs, err := d.Auth.SitePublishers(ctx, c.site.ID, c.def.Perms.Publish, e.Locale)
			if err != nil {
				return nil, fail(ctx, "site publishers", err)
			}
			for _, p := range pubs {
				if p.ID != c.user.ID && p.Email != "" {
					emails = append(emails, p.Email)
				}
			}
		}
		if len(emails) == 0 && !tgOn {
			return nil, problem(http.StatusNotFound, "no_recipients", "no one with publish permission can be reached")
		}

		key := fmt.Sprintf("%d:%s:%s", c.site.ID, c.def.Type, e.ID)
		wait, err := d.ReadyThrottle.Cooldown(ctx, key, readyCooldown)
		if err != nil {
			return nil, fail(ctx, "ready cooldown", err)
		}
		if wait > 0 {
			secs := strconv.Itoa(int(math.Ceil(wait.Seconds())))
			return nil, huma.ErrorWithHeaders(
				problem(http.StatusTooManyRequests, "throttled", "a ready-to-publish notice was just sent, try again later"),
				http.Header{"Retry-After": {secs}})
		}

		title := readyOneLine(cmp.Or(entryTitle(c.def, e), e.Slug, "Untitled"), 200)
		author := readyOneLine(cmp.Or(strings.TrimSpace(c.user.Name), c.user.Email), 120)
		siteName := readyOneLine(c.site.Name, 100)
		var link string
		if d.AdminHost != "" {
			path := fmt.Sprintf("/c/%s/%s?site=%d", url.PathEscape(c.def.Type), url.PathEscape(e.ID), c.site.ID)
			link = site.AdminURL(d.AdminHost, path)
		}
		locale := ""
		if len(c.site.Locales) > 1 && e.Locale != "" {
			locale = e.Locale
		}
		subject, mailText, tgText := buildReadyNotice(siteName, title, author, locale, link)

		var out ReadyNoticeOut
		if len(emails) > 0 {
			if d.sendUserMail(ctx, "ready-to-publish", notify.Mail{To: emails, Subject: subject, Text: mailText}) {
				out.Email = len(emails)
			}
		}
		if tgOn {
			tgCtx, cancel := context.WithTimeout(ctx, userMailTimeout)
			err := d.Telegram.Send(tgCtx, chatID, tgText)
			cancel()
			if err != nil {
				slog.WarnContext(ctx, "adminapi: ready-to-publish telegram not sent", "err", err)
			} else {
				out.Telegram = true
			}
		}
		if out.Email == 0 && !out.Telegram {
			d.ReadyThrottle.ClearCooldown(ctx, key)
			return nil, problem(http.StatusBadGateway, "notify_failed", "could not send the notification")
		}
		return &readyNoticeResp{Body: out}, nil
	})
}

// buildReadyNotice renders the plain-text e-mail subject, e-mail body and Telegram message.
func buildReadyNotice(siteName, title, author, locale, link string) (subject, mailText, tgText string) {
	subject = fmt.Sprintf("[%s] Ready to publish: %s", siteName, title)

	var mail strings.Builder
	mail.WriteString(author + " marked \"" + title + "\" as ready to publish on " + siteName + ".\n")
	if locale != "" {
		mail.WriteString("Language: " + locale + "\n")
	}
	if link != "" {
		mail.WriteString("\nOpen in the admin: " + link + "\n")
	}

	var tg strings.Builder
	tg.WriteString(subject + "\n")
	tg.WriteString("By: " + author + "\n")
	if locale != "" {
		tg.WriteString("Language: " + locale + "\n")
	}
	if link != "" {
		tg.WriteString(link + "\n")
	}

	return subject, mail.String(), truncateUTF16(tg.String(), readyTelegramMax)
}

// readyOneLine strips control characters, collapses whitespace to single spaces and trims to maxRunes.
func readyOneLine(s string, maxRunes int) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(cleaned), " ")
	if utf8.RuneCountInString(s) > maxRunes {
		return string([]rune(s)[:maxRunes-1]) + "…"
	}
	return s
}

// truncateUTF16 trims text to at most maxUnits UTF-16 code units, matching Telegram's message limit.
func truncateUTF16(text string, maxUnits int) string {
	if len(utf16.Encode([]rune(text))) <= maxUnits {
		return text
	}
	n := 0
	for i, r := range text {
		w := utf16.RuneLen(r)
		if n+w > maxUnits-1 {
			return text[:i] + "…"
		}
		n += w
	}
	return text
}
