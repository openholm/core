package app

import (
	"bufio"
	"context"
	"io"
	"net"
	"strings"
	"testing"

	"openholm.com/core/config"
	"openholm.com/core/module"
)

func TestMailTestCommand(t *testing.T) {
	a, out, _ := newApp(t)
	err := runCmd(a, "", "mail", "test", "to@example.com")
	if err == nil || err.Error() != "SMTP is not configured" {
		t.Fatalf("err = %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("output = %q", out.String())
	}
	if err := runCmd(a, "", "mail", "test"); err == nil {
		t.Error("no address accepted")
	}
}

// plainSMTP accepts one mail without STARTTLS and reports the RCPT line.
func plainSMTP(t *testing.T) (port string, rcpt <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	ch := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		io.WriteString(conn, "220 fake\r\n")
		for {
			l, err := r.ReadString('\n')
			if err != nil {
				return
			}
			switch v := strings.ToUpper(strings.TrimSpace(l)); {
			case v == "DATA":
				io.WriteString(conn, "354 go\r\n")
				for {
					d, err := r.ReadString('\n')
					if err != nil || d == ".\r\n" {
						break
					}
				}
				io.WriteString(conn, "250 ok\r\n")
			case v == "QUIT":
				io.WriteString(conn, "221 bye\r\n")
				return
			default:
				if strings.HasPrefix(v, "RCPT TO:") {
					ch <- strings.TrimSpace(l)
				}
				io.WriteString(conn, "250 ok\r\n")
			}
		}
	}()
	_, port, _ = net.SplitHostPort(ln.Addr().String())
	return port, ch
}

func TestMailTestCommandSends(t *testing.T) {
	port, rcpt := plainSMTP(t)
	quietLogs(t)
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir(),
		SMTP: config.SMTPConfig{Host: "127.0.0.1", Port: port, From: "site@example.com"}}
	a, err := New(context.Background(), cfg, testdataTheme())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	var stdout strings.Builder
	a.stdout = &stdout
	if err := runCmd(a, "", "mail", "test", "to@example.com"); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "sent to to@example.com\n" {
		t.Errorf("output = %q", stdout.String())
	}
	if got := <-rcpt; got != "RCPT TO:<to@example.com>" {
		t.Errorf("rcpt = %q", got)
	}
}

func TestRegistrarMailerAndTelegram(t *testing.T) {
	var got module.Registrar
	newApp(t, siteMod{name: "probe", fn: func(r module.Registrar) { got = r }})
	if got.Mailer() == nil || got.Mailer().Configured() {
		t.Error("mailer must exist and be unconfigured without SMTP settings")
	}
	if got.Telegram() == nil || got.Telegram().Configured() {
		t.Error("telegram must exist and be unconfigured without a token")
	}
}

func TestRegistrarDataDir(t *testing.T) {
	var got module.Registrar
	a, _, _ := newApp(t, siteMod{name: "probe", fn: func(r module.Registrar) { got = r }})
	if dir := got.DataDir(); dir == "" || dir != a.cfg.DataDir {
		t.Errorf("DataDir = %q, want %q", dir, a.cfg.DataDir)
	}
}

func TestRegistrarAdminURL(t *testing.T) {
	var got module.Registrar
	probe := siteMod{name: "probe", fn: func(r module.Registrar) { got = r }}
	newAppAdmin(t, "admin.example.com", probe)
	if u := got.AdminURL("/inbox?m=7"); u != "https://admin.example.com/inbox?m=7" {
		t.Errorf("AdminURL = %q", u)
	}
	newApp(t, probe)
	if u := got.AdminURL("/inbox"); u != "" {
		t.Errorf("AdminURL without an admin host = %q, want empty", u)
	}
}
