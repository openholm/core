package adminapi

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"openholm.com/core/auth"
	"openholm.com/core/notify"
	"openholm.com/core/site"
)

// userMailTimeout bounds one mail to a user; user mail is sent inline and never retried.
const userMailTimeout = 10 * time.Second

// forgotTimeout bounds the whole detached forgot-password work: lookup, token and send.
const forgotTimeout = 15 * time.Second

// mailOn reports whether the installation can send mail.
func (d Deps) mailOn() bool { return d.Mailer != nil && d.Mailer.Configured() }

// sendUserMail sends m with the inline timeout and reports whether it went out. A failure is logged without
// the message, which holds a live link.
func (d Deps) sendUserMail(ctx context.Context, what string, m notify.Mail) bool {
	if !d.mailOn() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, userMailTimeout)
	defer cancel()
	if err := d.Mailer.Send(ctx, m); err != nil {
		slog.WarnContext(ctx, "adminapi: "+what+" mail not sent", "err", err)
		return false
	}
	return true
}

// resetMail makes a reset link for u and mails it when mail is on and u is not disabled. byOwner tells an owner's
// reset (the People screen) from the person's own request (forgot password). It returns the link and whether the
// mail went out; err is only a failure to make the link.
func resetMail(ctx context.Context, d Deps, u auth.User, byOwner bool) (url string, mailed bool, err error) {
	if d.AdminHost == "" {
		return "", false, errors.New("admin host not set")
	}
	tok, err := d.Auth.NewResetToken(ctx, u.ID)
	if err != nil {
		return "", false, err
	}
	url = site.AdminURL(d.AdminHost, "/reset?token="+tok)
	if u.DisabledAt != nil {
		return url, false, nil
	}
	product := d.productName(ctx)
	text := "Someone asked to set a new password for your " + product + " account.\n\n" +
		"Set a new password: " + url + "\n\n" +
		"The link works once, for 1 hour. If you did not ask for it, ignore this message.\n"
	if byOwner {
		text = "An owner of the " + product + " installation at " + d.AdminHost + " started a password reset for your account.\n\n" +
			"Set a new password: " + url + "\n\n" +
			"The link works once, for 1 hour.\n"
	}
	mailed = d.sendUserMail(ctx, "reset", notify.Mail{
		To:      []string{u.Email},
		Subject: "Reset your " + product + " password",
		Text:    text,
	})
	return url, mailed, nil
}

// inviteMail is the message that carries an invite link to email.
// name is the installation's product name, "" when none is set.
func inviteMail(by auth.User, st site.Site, role auth.Role, email, url, name string) notify.Mail {
	inviter := by.Name
	if strings.TrimSpace(inviter) == "" {
		inviter = by.Email
	}
	// With no name set the subject stays as it was.
	if name == "" {
		name = "openholm"
	}
	return notify.Mail{
		To:      []string{email},
		Subject: "You are invited to " + st.Name + " on " + name,
		Text: inviter + " invited you to " + st.Name + " as " + role.Name + ".\n\n" +
			"Create your account: " + url + "\n\n" +
			"The link works once, for 7 days.\n",
	}
}

// mailReset looks the address up and mails it a reset link, detached from the request so the answer never
// reflects how long the lookup or SMTP took. Unknown and disabled accounts get nothing.
func (d Deps) mailReset(ctx context.Context, email string) {
	ctx = context.WithoutCancel(ctx)
	if d.forgotJobs != nil {
		d.forgotJobs.Add(1)
	}
	go func() {
		if d.forgotJobs != nil {
			defer d.forgotJobs.Done()
		}
		// The whole body (lookup, token, send) has one deadline; the send inside also has its own 10 s.
		ctx, cancel := context.WithTimeout(ctx, forgotTimeout)
		defer cancel()
		u, err := d.Auth.UserByEmail(ctx, email)
		if errors.Is(err, auth.ErrNotFound) || (err == nil && u.DisabledAt != nil) {
			return
		}
		if err != nil {
			slog.ErrorContext(ctx, "adminapi: forgot password: user by email", "err", err)
			return
		}
		if _, _, err := resetMail(ctx, d, u, false); err != nil {
			slog.ErrorContext(ctx, "adminapi: forgot password: reset link", "err", err)
		}
	}()
}
