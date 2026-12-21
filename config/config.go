// Package config loads Openholm runtime settings: defaults, then YAML file, then env.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"openholm.com/core/site"
)

// Config holds the core runtime settings.
type Config struct {
	Addr      string `yaml:"addr"`       // OPENHOLM_ADDR
	DataDir   string `yaml:"data_dir"`   // OPENHOLM_DATA_DIR
	Release   string `yaml:"release"`    // OPENHOLM_RELEASE: image tag of this build
	AdminHost string `yaml:"admin_host"` // OPENHOLM_ADMIN_HOST: host serving the admin; empty disables it
	// Local dev only: the ports the browser reaches *.localhost hosts on, when not the default.
	// They make the preview links and the origins the admin and the preview allow each other.
	DevSitePort  string `yaml:"dev_site_port"`  // OPENHOLM_DEV_SITE_PORT: site hosts, e.g. 8080
	DevAdminPort string `yaml:"dev_admin_port"` // OPENHOLM_DEV_ADMIN_PORT: admin host, e.g. 5173 (Vite)
	// Dev reads a theme from its source dir when it exists and rebuilds the theme assets when a file under
	// a theme's assets/ changes (OPENHOLM_DEV=1).
	Dev bool `yaml:"dev"`
	// Storage is where media originals live: "local" (<DataDir>/media) or "s3".
	Storage string   `yaml:"storage"` // OPENHOLM_STORAGE
	S3      S3Config `yaml:"s3"`
	// Outgoing mail and the Telegram bot; both are optional and unconfigured by default.
	SMTP          SMTPConfig `yaml:"smtp"`
	TelegramToken string     `yaml:"telegram_token"` // OPENHOLM_TELEGRAM_BOT_TOKEN
	// Database is set by env only: its URL may carry a password.
	Database DatabaseConfig `yaml:"-"`
}

// MinPostgresConns is the smallest Postgres pool Openholm runs with: a row lock held over other work (db.Hold) keeps a
// connection while the work takes more, up to three such locks are live at once in a copy, and the work needs one.
const MinPostgresConns = 4

// DatabaseConfig picks the database. An empty URL (or "sqlite:") is SQLite at DBPath; a postgres:// URL is Postgres.
type DatabaseConfig struct {
	URL      string // OPENHOLM_DATABASE_URL
	Schema   string // OPENHOLM_DATABASE_SCHEMA: the Postgres schema of every openholm table, default openholm
	MaxConns int    // OPENHOLM_DATABASE_MAX_CONNS: Postgres pool size, default 10, at least 4 (SQLite: one)
	// MigrateOnStart runs the pending migrations when the server starts (OPENHOLM_MIGRATE_ON_START, default on).
	MigrateOnStart bool
}

// SMTPConfig reaches the mail server. Mail is configured when Host and From are set. Credentials live in config only.
type SMTPConfig struct {
	Host     string `yaml:"host"`     // OPENHOLM_SMTP_HOST
	Port     string `yaml:"port"`     // OPENHOLM_SMTP_PORT: default 587 (STARTTLS); 465 is implicit TLS
	User     string `yaml:"user"`     // OPENHOLM_SMTP_USER: empty = no sign-in
	Password string `yaml:"password"` // OPENHOLM_SMTP_PASSWORD
	From     string `yaml:"from"`     // OPENHOLM_SMTP_FROM: "addr@host" or "Name <addr@host>"
}

// S3Config reaches an S3-compatible bucket (AWS, DO Spaces, R2, MinIO). Credentials live in config only.
type S3Config struct {
	Endpoint  string `yaml:"endpoint"`   // OPENHOLM_S3_ENDPOINT: "https://host" or "http://host:port"; no scheme means https
	Bucket    string `yaml:"bucket"`     // OPENHOLM_S3_BUCKET
	Region    string `yaml:"region"`     // OPENHOLM_S3_REGION
	AccessKey string `yaml:"access_key"` // OPENHOLM_S3_ACCESS_KEY
	SecretKey string `yaml:"secret_key"` // OPENHOLM_S3_SECRET_KEY
	Prefix    string `yaml:"prefix"`     // OPENHOLM_S3_PREFIX: put before every key
	PathStyle bool   `yaml:"path_style"` // OPENHOLM_S3_PATH_STYLE: bucket in the path, not the host name
	// PublicURL is the http(s) origin that serves the root of the bucket to anyone, with no slash at the end; empty:
	// the core serves all media (OPENHOLM_S3_PUBLIC_URL). Only storage s3 uses it.
	PublicURL string `yaml:"public_url"`
}

// Load builds a Config. Env (via lookup) wins over the file, the file wins
// over defaults. An empty path or a missing file means "no file".
func Load(path string, lookup func(string) (string, bool)) (Config, error) {
	c := Config{Addr: ":8080", DataDir: "./data", Release: "dev", Storage: "local", SMTP: SMTPConfig{Port: "587"},
		Database: DatabaseConfig{Schema: "openholm", MaxConns: 10, MigrateOnStart: true}}

	if path != "" {
		b, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := yaml.Unmarshal(b, &c); err != nil {
				return Config{}, fmt.Errorf("config %s: %w", path, err)
			}
		case errors.Is(err, fs.ErrNotExist):
			// no file: keep defaults
		default:
			return Config{}, fmt.Errorf("config %s: %w", path, err)
		}
	}

	for _, e := range []struct {
		key string
		dst *string
	}{
		{"OPENHOLM_ADDR", &c.Addr},
		{"OPENHOLM_DATA_DIR", &c.DataDir},
		{"OPENHOLM_RELEASE", &c.Release},
		{"OPENHOLM_ADMIN_HOST", &c.AdminHost},
		{"OPENHOLM_DEV_SITE_PORT", &c.DevSitePort},
		{"OPENHOLM_DEV_ADMIN_PORT", &c.DevAdminPort},
		{"OPENHOLM_STORAGE", &c.Storage},
		{"OPENHOLM_S3_ENDPOINT", &c.S3.Endpoint},
		{"OPENHOLM_S3_BUCKET", &c.S3.Bucket},
		{"OPENHOLM_S3_REGION", &c.S3.Region},
		{"OPENHOLM_S3_ACCESS_KEY", &c.S3.AccessKey},
		{"OPENHOLM_S3_SECRET_KEY", &c.S3.SecretKey},
		{"OPENHOLM_S3_PREFIX", &c.S3.Prefix},
		{"OPENHOLM_S3_PUBLIC_URL", &c.S3.PublicURL},
		{"OPENHOLM_SMTP_HOST", &c.SMTP.Host},
		{"OPENHOLM_SMTP_PORT", &c.SMTP.Port},
		{"OPENHOLM_SMTP_USER", &c.SMTP.User},
		{"OPENHOLM_SMTP_PASSWORD", &c.SMTP.Password},
		{"OPENHOLM_SMTP_FROM", &c.SMTP.From},
		{"OPENHOLM_TELEGRAM_BOT_TOKEN", &c.TelegramToken},
		{"OPENHOLM_DATABASE_URL", &c.Database.URL},
		{"OPENHOLM_DATABASE_SCHEMA", &c.Database.Schema},
	} {
		if v, ok := lookup(e.key); ok && v != "" {
			*e.dst = v
		}
	}
	for _, b := range []struct {
		key string
		dst *bool
	}{{"OPENHOLM_DEV", &c.Dev}, {"OPENHOLM_S3_PATH_STYLE", &c.S3.PathStyle}, {"OPENHOLM_MIGRATE_ON_START", &c.Database.MigrateOnStart}} {
		if v, ok := lookup(b.key); ok && v != "" {
			on, err := strconv.ParseBool(v)
			if err != nil {
				return Config{}, fmt.Errorf("config: %s %q is not a boolean", b.key, v)
			}
			*b.dst = on
		}
	}
	if v, ok := lookup("OPENHOLM_DATABASE_MAX_CONNS"); ok && v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return Config{}, fmt.Errorf("config: OPENHOLM_DATABASE_MAX_CONNS %q is not a positive number", v)
		}
		c.Database.MaxConns = n
	}
	// The URL is not quoted in the error: it may carry a password.
	if u := c.Database.URL; u != "" && u != "sqlite:" && !isPostgresURL(u) {
		return Config{}, errors.New("config: OPENHOLM_DATABASE_URL must be empty, sqlite: or a postgres:// URL")
	}
	if isPostgresURL(c.Database.URL) && c.Database.MaxConns < MinPostgresConns {
		return Config{}, fmt.Errorf("config: OPENHOLM_DATABASE_MAX_CONNS must be at least %d on PostgreSQL", MinPostgresConns)
	}
	c.AdminHost = site.NormalizeHost(c.AdminHost)
	for _, p := range []struct{ name, val string }{{"dev_site_port", c.DevSitePort}, {"dev_admin_port", c.DevAdminPort}, {"smtp.port", c.SMTP.Port}} {
		if p.val != "" && !validPort(p.val) {
			return Config{}, fmt.Errorf("config: %s %q is not a port", p.name, p.val)
		}
	}
	if c.SMTP.Port == "" {
		c.SMTP.Port = "587"
	}
	if c.S3.PublicURL != "" {
		origin, ok := parseOrigin(c.S3.PublicURL)
		if !ok {
			return Config{}, fmt.Errorf("config: s3.public_url %q is not an http(s) origin like https://media.example.com", c.S3.PublicURL)
		}
		c.S3.PublicURL = origin
	}
	switch c.Storage {
	case "", "local":
		c.Storage = "local"
	case "s3":
		if c.S3.Endpoint == "" || c.S3.Bucket == "" {
			return Config{}, errors.New("config: storage s3 needs s3.endpoint and s3.bucket")
		}
	default:
		return Config{}, fmt.Errorf("config: storage %q is not local or s3", c.Storage)
	}
	return c, nil
}

// originRe is a lower-case http(s) origin: a host name or an IPv4 address (an IDN in punycode), and maybe a port.
var originRe = regexp.MustCompile(`^https?://[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?(?::([0-9]+))?$`)

// parseOrigin returns v in lower case without one trailing slash, when it is an http(s) origin.
func parseOrigin(v string) (string, bool) {
	v = strings.TrimSuffix(strings.ToLower(v), "/")
	m := originRe.FindStringSubmatch(v)
	if m == nil || (m[1] != "" && !validPort(m[1])) {
		return "", false
	}
	return v, true
}

// validPort reports whether p is all digits and in 1..65535.
func validPort(p string) bool {
	n, err := strconv.ParseUint(p, 10, 16)
	return err == nil && n >= 1 && p[0] != '+'
}

// Postgres reports whether the database is Postgres.
func (c Config) Postgres() bool { return isPostgresURL(c.Database.URL) }

func isPostgresURL(u string) bool {
	return strings.HasPrefix(u, "postgres://") || strings.HasPrefix(u, "postgresql://")
}

// DBPath returns the SQLite database file path.
func (c Config) DBPath() string { return filepath.Join(c.DataDir, "openholm.db") }
