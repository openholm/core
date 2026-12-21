package notify

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

	"openholm.com/core/config"
)

// sendTimeout bounds one Send, dial to QUIT.
const sendTimeout = 10 * time.Second

type smtpMailer struct {
	cfg config.SMTPConfig
	tls *tls.Config // nil = defaults for the host; set by tests
	// Test seams: TLS from the first byte on a port other than 465; a bound other than sendTimeout.
	implicitTLS bool
	timeout     time.Duration
}

// NewMailer returns the mailer of c; it is unconfigured unless Host and From are set.
func NewMailer(c config.SMTPConfig) Mailer { return &smtpMailer{cfg: c} }

func (m *smtpMailer) Configured() bool { return m.cfg.Host != "" && m.cfg.From != "" }

func (m *smtpMailer) tlsConfig() *tls.Config {
	if m.tls != nil {
		return m.tls
	}
	return &tls.Config{ServerName: m.cfg.Host, MinVersion: tls.VersionTLS12}
}

// Send delivers mm. STARTTLS is used whenever the server offers it (port 465 starts with TLS); the password goes
// only over TLS. Errors never hold the password.
func (m *smtpMailer) Send(ctx context.Context, mm Mail) error {
	if !m.Configured() {
		return ErrNotConfigured
	}
	from, err := mail.ParseAddress(m.cfg.From)
	if err != nil {
		return errors.New("smtp: the From address is invalid")
	}
	msg, rcpts, err := m.build(from, mm)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, cmp.Or(m.timeout, sendTimeout))
	defer cancel()
	port := m.cfg.Port
	if port == "" {
		port = "587"
	}
	addr := net.JoinHostPort(m.cfg.Host, port)
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("smtp: connect %s: %w", addr, unwrapNet(err))
	}
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	// A cancelled context closes the connection, which fails the blocked read or write.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	secure := false
	if port == "465" || m.implicitTLS {
		tc := tls.Client(conn, m.tlsConfig())
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return fmt.Errorf("smtp: TLS: %w", err)
		}
		conn, secure = tc, true
	}
	c, err := smtp.NewClient(conn, m.cfg.Host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("smtp: greeting: %w", err)
	}
	defer c.Close()
	// The From domain names us: some servers refuse a bare "localhost".
	if err := c.Hello(addrDomain(from.Address)); err != nil {
		return fmt.Errorf("smtp: EHLO: %w", err)
	}
	if !secure {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(m.tlsConfig()); err != nil {
				return fmt.Errorf("smtp: STARTTLS: %w", err)
			}
			secure = true
		}
	}
	if m.cfg.User != "" {
		if !secure {
			return errors.New("smtp: the server offers no TLS; the password is not sent in clear")
		}
		if err := c.Auth(smtp.PlainAuth("", m.cfg.User, m.cfg.Password, m.cfg.Host)); err != nil {
			return fmt.Errorf("smtp: sign-in refused: %w", scrub(err, m.cfg.Password))
		}
	}
	if err := c.Mail(from.Address); err != nil {
		return fmt.Errorf("smtp: sender refused: %w", err)
	}
	for _, r := range rcpts {
		if err := c.Rcpt(r); err != nil {
			return fmt.Errorf("smtp: recipient %s refused: %w", r, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("smtp: DATA: %w", err)
	}
	if _, err := io.WriteString(w, msg); err != nil {
		return fmt.Errorf("smtp: write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp: message refused: %w", err)
	}
	c.Quit()
	return nil
}

// addrDomain is the part of an address after its last "@".
func addrDomain(addr string) string { return addr[strings.LastIndex(addr, "@")+1:] }

// build renders the message and lists the envelope recipients.
func (m *smtpMailer) build(from *mail.Address, mm Mail) (string, []string, error) {
	if len(mm.To) == 0 {
		return "", nil, errors.New("smtp: no recipient")
	}
	var to, rcpts []string
	for _, s := range mm.To {
		a, err := parseAddr(s)
		if err != nil {
			return "", nil, fmt.Errorf("smtp: recipient %q is invalid", s)
		}
		to = append(to, a.String())
		rcpts = append(rcpts, a.Address)
	}
	var replyTo string
	if mm.ReplyTo != "" {
		a, err := parseAddr(mm.ReplyTo)
		if err != nil {
			// The reply-to is often a visitor's input: it stays out of errors and logs.
			return "", nil, errors.New("smtp: reply-to is invalid")
		}
		replyTo = a.String()
	}
	id := make([]byte, 16)
	rand.Read(id)
	domain := addrDomain(from.Address)

	var b strings.Builder
	h := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	h("From", from.String())
	h("To", strings.Join(to, ", "))
	if replyTo != "" {
		h("Reply-To", replyTo)
	}
	h("Subject", mime.QEncoding.Encode("utf-8", oneLine(mm.Subject)))
	h("Date", time.Now().Format(time.RFC1123Z))
	h("Message-ID", "<"+hex.EncodeToString(id)+"@"+domain+">")
	h("MIME-Version", "1.0")
	h("Content-Type", "text/plain; charset=utf-8")
	h("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	qp.Write([]byte(mm.Text))
	qp.Close()
	return b.String(), rcpts, nil
}

// parseAddr parses one address; a line break (header injection) is refused.
func parseAddr(s string) (*mail.Address, error) {
	if strings.ContainsAny(s, "\r\n") {
		return nil, errors.New("line break")
	}
	return mail.ParseAddress(s)
}

// oneLine turns line breaks into spaces: a subject is one header line.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' {
			return ' '
		}
		return r
	}, s)
}

// unwrapNet drops the "dial tcp addr:" wrapping so the message stays short.
func unwrapNet(err error) error {
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Err != nil {
		return oe.Err
	}
	return err
}

// scrub removes the password from an error text, in case a server echoes it.
func scrub(err error, secret string) error {
	if secret == "" || !strings.Contains(err.Error(), secret) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), secret, "***"))
}
