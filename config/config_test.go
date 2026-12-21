package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func noEnv(string) (string, bool) { return "", false }

func writeFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "openholm.yaml")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load("", noEnv)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{Addr: ":8080", DataDir: "./data", Release: "dev", Storage: "local", SMTP: SMTPConfig{Port: "587"},
		Database: DatabaseConfig{Schema: "openholm", MaxConns: 10, MigrateOnStart: true}}
	if c != want {
		t.Fatalf("got %+v, want %+v", c, want)
	}
	if got := c.DBPath(); got != "data/openholm.db" {
		t.Fatalf("DBPath = %q, want %q", got, "data/openholm.db")
	}
}

func TestLoadFileThenEnv(t *testing.T) {
	p := writeFile(t, "addr: \":9000\"\ndata_dir: /x\n")
	env := map[string]string{"OPENHOLM_ADDR": ":7000"}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	c, err := Load(p, lookup)
	if err != nil {
		t.Fatal(err)
	}
	if c.Addr != ":7000" {
		t.Errorf("Addr = %q, want :7000 (env wins over file)", c.Addr)
	}
	if c.DataDir != "/x" {
		t.Errorf("DataDir = %q, want /x (file wins over default)", c.DataDir)
	}
}

func TestLoadMissingFileIsNotError(t *testing.T) {
	c, err := Load("/nope.yaml", noEnv)
	if err != nil {
		t.Fatal(err)
	}
	want := Config{Addr: ":8080", DataDir: "./data", Release: "dev", Storage: "local", SMTP: SMTPConfig{Port: "587"},
		Database: DatabaseConfig{Schema: "openholm", MaxConns: 10, MigrateOnStart: true}}
	if c != want {
		t.Fatalf("got %+v, want %+v", c, want)
	}
}

func TestLoadBadYAML(t *testing.T) {
	p := writeFile(t, "addr: [")
	_, err := Load(p, noEnv)
	if err == nil {
		t.Fatal("want error for bad YAML")
	}
	if !strings.Contains(err.Error(), p) {
		t.Fatalf("error %q does not mention path %q", err, p)
	}
}

func TestLoadRelease(t *testing.T) {
	c, err := Load("", noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if c.Release != "dev" {
		t.Errorf("default Release = %q, want dev", c.Release)
	}
	lookup := func(k string) (string, bool) {
		if k == "OPENHOLM_RELEASE" {
			return "abc", true
		}
		return "", false
	}
	c, err = Load("", lookup)
	if err != nil {
		t.Fatal(err)
	}
	if c.Release != "abc" {
		t.Errorf("Release = %q, want abc (from OPENHOLM_RELEASE)", c.Release)
	}
}

func TestAdminHostConfig(t *testing.T) {
	lookup := func(k string) (string, bool) {
		if k == "OPENHOLM_ADMIN_HOST" {
			return "Admin.Platform.Test.", true
		}
		return "", false
	}
	c, err := Load("", lookup)
	if err != nil {
		t.Fatal(err)
	}
	if c.AdminHost != "admin.platform.test" {
		t.Errorf("AdminHost = %q, want admin.platform.test", c.AdminHost)
	}
	c, err = Load(writeFile(t, "admin_host: Files.Example:8080\n"), noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if c.AdminHost != "files.example" {
		t.Errorf("file AdminHost = %q, want files.example", c.AdminHost)
	}
}

func TestDevPorts(t *testing.T) {
	env := map[string]string{"OPENHOLM_DEV_SITE_PORT": "8080", "OPENHOLM_DEV_ADMIN_PORT": "5173"}
	c, err := Load("", func(k string) (string, bool) { v, ok := env[k]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	if c.DevSitePort != "8080" || c.DevAdminPort != "5173" {
		t.Errorf("dev ports = %q %q", c.DevSitePort, c.DevAdminPort)
	}
	if c, err = Load(writeFile(t, "dev_site_port: \"18080\"\n"), noEnv); err != nil || c.DevSitePort != "18080" {
		t.Errorf("file dev_site_port = %q, %v", c.DevSitePort, err)
	}
	for _, bad := range []string{"0", "70000", "80a", "+80", ":80"} {
		if _, err := Load(writeFile(t, "dev_admin_port: \""+bad+"\"\n"), noEnv); err == nil {
			t.Errorf("dev_admin_port %q accepted", bad)
		}
	}
}

func TestDevFlag(t *testing.T) {
	env := func(v string) func(string) (string, bool) {
		return func(k string) (string, bool) { return v, k == "OPENHOLM_DEV" }
	}
	if c, err := Load("", noEnv); err != nil || c.Dev {
		t.Errorf("default Dev = %v, %v", c.Dev, err)
	}
	for v, want := range map[string]bool{"1": true, "true": true, "0": false, "false": false} {
		if c, err := Load("", env(v)); err != nil || c.Dev != want {
			t.Errorf("OPENHOLM_DEV=%s: Dev = %v, %v", v, c.Dev, err)
		}
	}
	if c, err := Load(writeFile(t, "dev: true\n"), noEnv); err != nil || !c.Dev {
		t.Errorf("file dev: %v, %v", c.Dev, err)
	}
	if c, err := Load(writeFile(t, "dev: true\n"), env("0")); err != nil || c.Dev {
		t.Errorf("env 0 must win over the file: %v, %v", c.Dev, err)
	}
	if _, err := Load("", env("maybe")); err == nil {
		t.Error("OPENHOLM_DEV=maybe accepted")
	}
}

func TestStorageConfig(t *testing.T) {
	envOf := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	p := writeFile(t, "storage: s3\ns3:\n  endpoint: https://s3.example.com\n  bucket: files\n  region: eu-central-1\n  access_key: AK\n  secret_key: SK\n  prefix: openholm/\n  path_style: true\n")
	c, err := Load(p, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	want := S3Config{Endpoint: "https://s3.example.com", Bucket: "files", Region: "eu-central-1", AccessKey: "AK", SecretKey: "SK", Prefix: "openholm/", PathStyle: true}
	if c.Storage != "s3" || c.S3 != want {
		t.Errorf("file: %q %+v", c.Storage, c.S3)
	}

	c, err = Load("", envOf(map[string]string{
		"OPENHOLM_STORAGE": "s3", "OPENHOLM_S3_ENDPOINT": "http://minio:9000", "OPENHOLM_S3_BUCKET": "b", "OPENHOLM_S3_REGION": "us-east-1",
		"OPENHOLM_S3_ACCESS_KEY": "a", "OPENHOLM_S3_SECRET_KEY": "s", "OPENHOLM_S3_PREFIX": "p", "OPENHOLM_S3_PATH_STYLE": "1",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want = S3Config{Endpoint: "http://minio:9000", Bucket: "b", Region: "us-east-1", AccessKey: "a", SecretKey: "s", Prefix: "p", PathStyle: true}
	if c.Storage != "s3" || c.S3 != want {
		t.Errorf("env: %q %+v", c.Storage, c.S3)
	}

	for name, env := range map[string]map[string]string{
		"unknown driver": {"OPENHOLM_STORAGE": "ftp"},
		"s3 no bucket":   {"OPENHOLM_STORAGE": "s3", "OPENHOLM_S3_ENDPOINT": "http://minio:9000"},
		"s3 no endpoint": {"OPENHOLM_STORAGE": "s3", "OPENHOLM_S3_BUCKET": "b"},
		"bad path style": {"OPENHOLM_S3_PATH_STYLE": "maybe"},
	} {
		if _, err := Load("", envOf(env)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestPublicURL(t *testing.T) {
	envOf := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	for in, want := range map[string]string{
		"":                           "",
		"https://media.site.test":    "https://media.site.test",
		"https://media.site.test/":   "https://media.site.test",
		"HTTPS://Media.Site.test/":   "https://media.site.test",
		"http://localhost:8333":      "http://localhost:8333",
		"http://127.0.0.1:8333/":     "http://127.0.0.1:8333",
		"https://xn--e1afmkfd.dev:1": "https://xn--e1afmkfd.dev:1",
	} {
		c, err := Load("", envOf(map[string]string{"OPENHOLM_S3_PUBLIC_URL": in}))
		if err != nil || c.S3.PublicURL != want {
			t.Errorf("env %q: %q, %v, want %q", in, c.S3.PublicURL, err, want)
		}
	}
	if c, err := Load(writeFile(t, "s3:\n  public_url: https://media.site.test/\n"), noEnv); err != nil || c.S3.PublicURL != "https://media.site.test" {
		t.Errorf("file: %q, %v", c.S3.PublicURL, err)
	}

	for _, in := range []string{"ftp://x", "https://x/path", "media.site.test", "https://", "https:///", "https://x//", "https://x?q", "https://x/#f",
		"https://u:p@x", "https://x:", "https://x:a", "https://x:70000", "https://x:0", "https://a b", "https://x,y", `https://x"`, "https://медиа.dev", " "} {
		for _, st := range []string{"local", "s3"} {
			_, err := Load("", envOf(map[string]string{"OPENHOLM_STORAGE": st, "OPENHOLM_S3_ENDPOINT": "https://e", "OPENHOLM_S3_BUCKET": "b", "OPENHOLM_S3_PUBLIC_URL": in}))
			if err == nil || !strings.Contains(err.Error(), "s3.public_url") {
				t.Errorf("storage %s, %q: err = %v, want one naming s3.public_url", st, in, err)
			}
		}
	}
}

func TestLoadSMTPEnv(t *testing.T) {
	envOf := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	c, err := Load("", envOf(map[string]string{
		"OPENHOLM_SMTP_HOST": "smtp.example.com", "OPENHOLM_SMTP_PORT": "465", "OPENHOLM_SMTP_USER": "u", "OPENHOLM_SMTP_PASSWORD": "p",
		"OPENHOLM_SMTP_FROM": "Openholm <site@example.com>", "OPENHOLM_TELEGRAM_BOT_TOKEN": "123:abc",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := SMTPConfig{Host: "smtp.example.com", Port: "465", User: "u", Password: "p", From: "Openholm <site@example.com>"}
	if c.SMTP != want || c.TelegramToken != "123:abc" {
		t.Errorf("env: %+v %q", c.SMTP, c.TelegramToken)
	}

	c, err = Load("", envOf(map[string]string{"OPENHOLM_SMTP_HOST": "h", "OPENHOLM_SMTP_FROM": "a@b.c"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.SMTP.Port != "587" || c.SMTP.User != "" {
		t.Errorf("defaults: %+v", c.SMTP)
	}

	p := writeFile(t, "smtp:\n  host: mail.example.com\n  from: a@b.c\ntelegram_token: \"9:z\"\n")
	c, err = Load(p, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if c.SMTP.Host != "mail.example.com" || c.SMTP.Port != "587" || c.TelegramToken != "9:z" {
		t.Errorf("file: %+v %q", c.SMTP, c.TelegramToken)
	}

	if _, err := Load("", envOf(map[string]string{"OPENHOLM_SMTP_PORT": "mail"})); err == nil {
		t.Error("bad smtp port accepted")
	}
}

func TestConfigDatabaseEnv(t *testing.T) {
	c, err := Load("", noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if want := (DatabaseConfig{Schema: "openholm", MaxConns: 10, MigrateOnStart: true}); c.Database != want {
		t.Errorf("defaults = %+v, want %+v", c.Database, want)
	}
	if c.Postgres() {
		t.Error("Postgres() = true without a URL")
	}

	env := map[string]string{
		"OPENHOLM_DATABASE_URL":       "postgres://u:p@db:5432/site?sslmode=disable",
		"OPENHOLM_DATABASE_SCHEMA":    "client",
		"OPENHOLM_DATABASE_MAX_CONNS": "25",
		"OPENHOLM_MIGRATE_ON_START":   "0",
	}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	c, err = Load("", lookup)
	if err != nil {
		t.Fatal(err)
	}
	want := DatabaseConfig{URL: "postgres://u:p@db:5432/site?sslmode=disable", Schema: "client", MaxConns: 25}
	if c.Database != want {
		t.Errorf("overrides = %+v, want %+v", c.Database, want)
	}
	if !c.Postgres() {
		t.Error("Postgres() = false with a postgres:// URL")
	}

	for v, on := range map[string]bool{"false": false, "1": true, "true": true} {
		env := map[string]string{"OPENHOLM_MIGRATE_ON_START": v}
		c, err := Load("", func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		if err != nil || c.Database.MigrateOnStart != on {
			t.Errorf("OPENHOLM_MIGRATE_ON_START=%s: %v, %v; want %v", v, c.Database.MigrateOnStart, err, on)
		}
	}

	for url, pg := range map[string]bool{"sqlite:": false, "postgresql://db/site": true} {
		env := map[string]string{"OPENHOLM_DATABASE_URL": url}
		c, err := Load("", func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		if err != nil || c.Postgres() != pg {
			t.Errorf("URL %s: Postgres() = %v, %v; want %v", url, c.Postgres(), err, pg)
		}
	}

	// A Postgres pool below MinPostgresConns could deadlock on its row locks; SQLite does not use the setting.
	for n, ok := range map[string]bool{"3": false, "4": true} {
		env := map[string]string{"OPENHOLM_DATABASE_URL": "postgres://u:secret@db/site", "OPENHOLM_DATABASE_MAX_CONNS": n}
		_, err := Load("", func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		if ok != (err == nil) {
			t.Errorf("Postgres with MAX_CONNS=%s: err = %v, want ok %v", n, err, ok)
		}
		if err != nil && err.Error() != "config: OPENHOLM_DATABASE_MAX_CONNS must be at least 4 on PostgreSQL" {
			t.Errorf("MAX_CONNS=%s: error %q", n, err)
		}
	}
	if _, err := Load("", func(k string) (string, bool) {
		v, ok := map[string]string{"OPENHOLM_DATABASE_MAX_CONNS": "1"}[k]
		return v, ok
	}); err != nil {
		t.Errorf("SQLite with MAX_CONNS=1: %v", err)
	}

	for k, v := range map[string]string{
		"OPENHOLM_DATABASE_URL":       "mysql://u:secret@db/site",
		"OPENHOLM_DATABASE_MAX_CONNS": "0",
		"OPENHOLM_MIGRATE_ON_START":   "maybe",
	} {
		env := map[string]string{k: v}
		_, err := Load("", func(k string) (string, bool) { v, ok := env[k]; return v, ok })
		if err == nil {
			t.Errorf("%s=%s: want an error", k, v)
			continue
		}
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: error %q shows the password", k, err)
		}
	}
}
