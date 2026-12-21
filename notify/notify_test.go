package notify

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"strings"
	"testing"
	"time"

	"openholm.com/core/config"
)

// fakeSMTP is a one-shot SMTP server: it records the envelope and the message of the first mail.
type fakeSMTP struct {
	ln          net.Listener
	startTLS    bool // offer STARTTLS
	implicit    bool // TLS from the first byte, as on port 465
	sawSTARTTLS bool // the client asked for STARTTLS
	cert        tls.Certificate
	from        string
	rcpt        []string
	data        string
	auth        string // the AUTH line, when sent
	ehlo        string // the EHLO line
	sawTLS      bool   // AUTH or MAIL came over TLS
	done        chan struct{}
}

func selfSigned(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func newFakeSMTP(t *testing.T, startTLS bool) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSMTP{ln: ln, startTLS: startTLS, cert: selfSigned(t), done: make(chan struct{})}
	t.Cleanup(func() { ln.Close() })
	go s.serve()
	return s
}

// newImplicitTLSFakeSMTP is a fakeSMTP that speaks TLS from the first byte and offers no STARTTLS.
func newImplicitTLSFakeSMTP(t *testing.T) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSMTP{ln: ln, implicit: true, cert: selfSigned(t), done: make(chan struct{})}
	t.Cleanup(func() { ln.Close() })
	go s.serve()
	return s
}

// silentServer accepts connections and never says a word, so a client waits for the greeting.
func silentServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var conns []net.Conn
	accepted := make(chan struct{})
	go func() {
		defer close(accepted)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns = append(conns, c)
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		<-accepted
		for _, c := range conns {
			c.Close()
		}
	})
	_, p, _ := net.SplitHostPort(ln.Addr().String())
	return p
}

func (s *fakeSMTP) port() string { _, p, _ := net.SplitHostPort(s.ln.Addr().String()); return p }

func (s *fakeSMTP) serve() {
	defer close(s.done)
	conn, err := s.ln.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	if s.implicit {
		tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{s.cert}})
		if err := tc.Handshake(); err != nil {
			return
		}
		s.sawTLS = true
		conn = tc
	}
	r, w := bufio.NewReader(conn), conn
	say := func(l string) { io.WriteString(w, l+"\r\n") }
	say("220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		verb := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(verb, "EHLO"):
			if s.ehlo == "" {
				s.ehlo = line
			}
			say("250-fake")
			if s.startTLS {
				say("250-STARTTLS")
			}
			say("250 AUTH PLAIN")
		case verb == "STARTTLS":
			s.sawSTARTTLS = true
			say("220 go ahead")
			tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{s.cert}})
			if err := tc.Handshake(); err != nil {
				return
			}
			s.sawTLS = true
			w, r = tc, bufio.NewReader(tc)
			say = func(l string) { io.WriteString(tc, l+"\r\n") }
		case strings.HasPrefix(verb, "AUTH"):
			s.auth = line
			say("235 ok")
		case strings.HasPrefix(verb, "MAIL FROM:"):
			s.from = line[len("MAIL FROM:"):]
			say("250 ok")
		case strings.HasPrefix(verb, "RCPT TO:"):
			s.rcpt = append(s.rcpt, line[len("RCPT TO:"):])
			say("250 ok")
		case verb == "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(strings.TrimPrefix(l, "."))
			}
			s.data = b.String()
			say("250 queued")
		case verb == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func testMailer(s *fakeSMTP, user, pass string) Mailer {
	m := NewMailer(config.SMTPConfig{Host: "127.0.0.1", Port: s.port(), User: user, Password: pass, From: "Openholm <site@example.com>"})
	m.(*smtpMailer).tls = &tls.Config{InsecureSkipVerify: true}
	return m
}

func TestMailerSendsSTARTTLS(t *testing.T) {
	s := newFakeSMTP(t, true)
	m := testMailer(s, "user", "secret")
	err := m.Send(context.Background(), Mail{To: []string{"to@example.com", "Two <two@example.com>"}, ReplyTo: "visitor@example.org",
		Subject: "Заявка", Text: "Привет\n.dot line\nend"})
	if err != nil {
		t.Fatal(err)
	}
	<-s.done
	if !s.sawTLS {
		t.Error("mail did not go over TLS")
	}
	if !strings.HasPrefix(s.auth, "AUTH PLAIN") {
		t.Errorf("auth = %q", s.auth)
	}
	if s.from != "<site@example.com>" {
		t.Errorf("MAIL FROM = %q", s.from)
	}
	if s.ehlo != "EHLO example.com" {
		t.Errorf("EHLO = %q, want the From domain", s.ehlo)
	}
	if len(s.rcpt) != 2 || s.rcpt[0] != "<to@example.com>" || s.rcpt[1] != "<two@example.com>" {
		t.Errorf("RCPT TO = %q", s.rcpt)
	}
	msg, err := mail.ReadMessage(strings.NewReader(s.data))
	if err != nil {
		t.Fatal(err)
	}
	h := msg.Header
	if got := h.Get("From"); got != `"Openholm" <site@example.com>` && got != "Openholm <site@example.com>" {
		t.Errorf("From = %q", got)
	}
	if got := h.Get("To"); !strings.Contains(got, "to@example.com") || !strings.Contains(got, "two@example.com") {
		t.Errorf("To = %q", got)
	}
	if got := h.Get("Reply-To"); got != "<visitor@example.org>" && got != "visitor@example.org" {
		t.Errorf("Reply-To = %q", got)
	}
	rawSubject := h.Get("Subject")
	if !strings.HasPrefix(rawSubject, "=?utf-8?") {
		t.Errorf("Subject not RFC 2047 encoded: %q", rawSubject)
	}
	if subj, err := new(mime.WordDecoder).DecodeHeader(rawSubject); err != nil || subj != "Заявка" {
		t.Errorf("Subject = %q, %v", subj, err)
	}
	if got := h.Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if h.Get("Message-ID") == "" || !strings.HasSuffix(h.Get("Message-ID"), "@example.com>") {
		t.Errorf("Message-ID = %q", h.Get("Message-ID"))
	}
	if _, err := mail.ParseDate(h.Get("Date")); err != nil {
		t.Errorf("Date = %q: %v", h.Get("Date"), err)
	}
	body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSuffix(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n"); got != "Привет\n.dot line\nend" {
		t.Errorf("body = %q", got)
	}
}

// Port 465 starts with TLS: the password and the mail go over it without a STARTTLS.
func TestMailerImplicitTLS(t *testing.T) {
	s := newImplicitTLSFakeSMTP(t)
	m := testMailer(s, "user", "secret")
	m.(*smtpMailer).implicitTLS = true
	if err := m.Send(context.Background(), Mail{To: []string{"to@example.com"}, Subject: "x", Text: "y"}); err != nil {
		t.Fatal(err)
	}
	<-s.done
	if !s.sawTLS || s.sawSTARTTLS || !strings.HasPrefix(s.auth, "AUTH PLAIN") || s.data == "" {
		t.Errorf("tls %v, starttls %v, auth %q, data %q", s.sawTLS, s.sawSTARTTLS, s.auth, s.data)
	}
}

// A server that never greets does not hold a send past its timeout.
func TestMailerTimeout(t *testing.T) {
	m := NewMailer(config.SMTPConfig{Host: "127.0.0.1", Port: silentServer(t), From: "site@example.com"})
	m.(*smtpMailer).timeout = 200 * time.Millisecond
	start := time.Now()
	err := m.Send(context.Background(), Mail{To: []string{"to@example.com"}, Subject: "x", Text: "y"})
	if err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("err = %v after %v", err, time.Since(start))
	}
}

// A cancelled context ends a send that waits on the server.
func TestMailerCancel(t *testing.T) {
	m := NewMailer(config.SMTPConfig{Host: "127.0.0.1", Port: silentServer(t), From: "site@example.com"})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	err := m.Send(ctx, Mail{To: []string{"to@example.com"}, Subject: "x", Text: "y"})
	if err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("err = %v after %v", err, time.Since(start))
	}
}

// Without a test override the server's certificate is checked: a self-signed one stops the send before the
// password or the mail goes out.
func TestMailerChecksCertificateByDefault(t *testing.T) {
	s := newFakeSMTP(t, true)
	m := NewMailer(config.SMTPConfig{Host: "127.0.0.1", Port: s.port(), User: "user", Password: "secret", From: "site@example.com"})
	err := m.Send(context.Background(), Mail{To: []string{"to@example.com"}, Subject: "x", Text: "y"})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("err = %v", err)
	}
	<-s.done
	if s.auth != "" || s.data != "" {
		t.Errorf("auth %q, data %q went to a server with an unchecked certificate", s.auth, s.data)
	}
}

func TestMailerRefusesPasswordWithoutTLS(t *testing.T) {
	s := newFakeSMTP(t, false)
	m := testMailer(s, "user", "secret")
	err := m.Send(context.Background(), Mail{To: []string{"to@example.com"}, Subject: "x", Text: "y"})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("err = %v", err)
	}
	if s.auth != "" {
		t.Errorf("password sent in clear: %q", s.auth)
	}
}

func TestMailerNoAuthWithoutTLS(t *testing.T) {
	s := newFakeSMTP(t, false)
	m := testMailer(s, "", "")
	if err := m.Send(context.Background(), Mail{To: []string{"to@example.com"}, Subject: "x", Text: "y"}); err != nil {
		t.Fatal(err)
	}
	<-s.done
	if s.auth != "" || s.data == "" {
		t.Errorf("auth = %q, data = %q", s.auth, s.data)
	}
}

func TestMailerRejectsHeaderInjection(t *testing.T) {
	s := newFakeSMTP(t, true)
	m := testMailer(s, "", "")
	for _, ml := range []Mail{
		{To: []string{"a@example.com\r\nBcc: x@example.com"}, Subject: "s", Text: "t"},
		{To: []string{"a@example.com"}, ReplyTo: "b@example.com\nBcc: x@example.com", Subject: "s", Text: "t"},
		{To: nil, Subject: "s", Text: "t"},
	} {
		if err := m.Send(context.Background(), ml); err == nil {
			t.Errorf("accepted %+v", ml)
		}
	}
	// A newline in the subject is encoded, never a new header.
	if err := m.Send(context.Background(), Mail{To: []string{"a@example.com"}, Subject: "s\r\nBcc: x@example.com", Text: "t"}); err != nil {
		t.Fatal(err)
	}
	<-s.done
	msg, err := mail.ReadMessage(strings.NewReader(s.data))
	if err != nil {
		t.Fatal(err)
	}
	if msg.Header.Get("Bcc") != "" {
		t.Error("subject injected a header")
	}
}

// A bad reply-to is a visitor's input: the error does not repeat it.
func TestMailerReplyToErrorHidesValue(t *testing.T) {
	m := NewMailer(config.SMTPConfig{Host: "127.0.0.1", Port: "1", From: "site@example.com"})
	err := m.Send(context.Background(), Mail{To: []string{"a@example.com"}, ReplyTo: "not an address secret-visitor", Subject: "s", Text: "t"})
	if err == nil || !strings.Contains(err.Error(), "reply-to") || strings.Contains(err.Error(), "secret-visitor") {
		t.Errorf("err = %v", err)
	}
}

func TestMailerNotConfigured(t *testing.T) {
	for _, c := range []config.SMTPConfig{{}, {Host: "smtp.example.com"}, {From: "a@example.com"}} {
		m := NewMailer(c)
		if m.Configured() {
			t.Errorf("%+v configured", c)
		}
		err := m.Send(context.Background(), Mail{To: []string{"a@example.com"}, Subject: "s", Text: "t"})
		if !errors.Is(err, ErrNotConfigured) {
			t.Errorf("%+v: err = %v", c, err)
		}
	}
	if !NewMailer(config.SMTPConfig{Host: "h", From: "a@example.com"}).Configured() {
		t.Error("host and from set but not configured")
	}
}

func TestTelegramSend(t *testing.T) {
	var gotPath, gotMethod string
	var gotForm map[string]string
	status, reply := http.StatusOK, `{"ok":true}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		r.ParseForm()
		gotForm = map[string]string{}
		for k := range r.PostForm {
			gotForm[k] = r.PostForm.Get(k)
		}
		w.WriteHeader(status)
		io.WriteString(w, reply)
	}))
	defer srv.Close()

	tg := NewTelegram("123:abc", srv.Client(), srv.URL)
	if !tg.Configured() {
		t.Fatal("not configured")
	}
	if err := tg.Send(context.Background(), "-100500", "New message"); err != nil {
		t.Fatal(err)
	}
	if gotMethod != "POST" || gotPath != "/bot123:abc/sendMessage" {
		t.Errorf("%s %s", gotMethod, gotPath)
	}
	if gotForm["chat_id"] != "-100500" || gotForm["text"] != "New message" || gotForm["disable_web_page_preview"] != "true" {
		t.Errorf("form = %v", gotForm)
	}

	status = http.StatusBadRequest
	reply = `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`
	err := tg.Send(context.Background(), "1", "x")
	if err == nil || !strings.Contains(err.Error(), "Bad Request: chat not found") {
		t.Errorf("err = %v", err)
	}
	if err != nil && strings.Contains(err.Error(), "123:abc") {
		t.Errorf("token in error: %v", err)
	}
}

func TestTelegramTransportErrorHidesToken(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // connection refused
	err := NewTelegram("123:abc", nil, url).Send(context.Background(), "1", "x")
	if err == nil || strings.Contains(err.Error(), "123:abc") {
		t.Errorf("err = %v", err)
	}
}

func TestTelegramNotConfigured(t *testing.T) {
	tg := NewTelegram("", nil, "")
	if tg.Configured() {
		t.Error("empty token configured")
	}
	if err := tg.Send(context.Background(), "1", "x"); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("err = %v", err)
	}
}
