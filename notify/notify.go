// Package notify sends mail and Telegram messages from the installation's own settings (SMTP and a bot token in
// the config). Both are optional: an unconfigured sender answers ErrNotConfigured and Configured() is false.
package notify

import (
	"context"
	"errors"
)

// ErrNotConfigured means the installation has no settings for the sender.
var ErrNotConfigured = errors.New("not configured")

// Mail is one plain-text message. From is the installation's SMTP From.
type Mail struct {
	To            []string // addresses, "a@b" or "Name <a@b>"
	ReplyTo       string   // optional
	Subject, Text string
}

// Mailer sends mail through the installation's SMTP server.
type Mailer interface {
	Configured() bool
	Send(ctx context.Context, m Mail) error
}

// Telegram sends a message through the installation's bot.
type Telegram interface {
	Configured() bool
	Send(ctx context.Context, chatID, text string) error
}
