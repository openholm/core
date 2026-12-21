package app

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"openholm.com/core/notify"
)

// mailTest sends a short test mail to one address, so an installation can check its SMTP settings.
func (a *App) mailTest(ctx context.Context, args []string) error {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return errors.New("mail test: usage: mail test <address>")
	}
	if !a.mailer.Configured() {
		return errors.New("SMTP is not configured")
	}
	addr := args[0]
	if _, err := mail.ParseAddress(addr); err != nil {
		return fmt.Errorf("mail test: %q is not an email address", addr)
	}
	err := a.mailer.Send(ctx, notify.Mail{To: []string{addr}, Subject: "openholm test mail",
		Text: "This is a test mail from your Openholm installation. If you read it, the SMTP settings work.\n"})
	if err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "sent to %s\n", addr)
	return nil
}
