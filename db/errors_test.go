package db

import (
	"context"
	"errors"
	"testing"
)

func TestIsUniqueByColumnAndIndex(t *testing.T) {
	ctx := context.Background()
	d := newTestDB(t)
	for _, q := range []string{
		`CREATE TABLE person (id INTEGER PRIMARY KEY, email TEXT NOT NULL, doc_id TEXT NOT NULL, locale TEXT NOT NULL)`,
		`CREATE UNIQUE INDEX idx_person_email ON person (email)`,
		`CREATE UNIQUE INDEX idx_person_doc_locale ON person (doc_id, locale)`,
		`CREATE UNIQUE INDEX idx_person_email_ci ON person (lower(email) COLLATE NOCASE, locale)`,
		`INSERT INTO person (id, email, doc_id, locale) VALUES (1, 'a@x', 'd1', 'en')`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("plain column", func(t *testing.T) {
		_, err := d.ExecContext(ctx, `INSERT INTO person (id, email, doc_id, locale) VALUES (2, 'a@x', 'd2', 'uk')`)
		if err == nil {
			t.Fatal("want unique violation")
		}
		for _, on := range []string{"", "email", "person.email"} {
			if !IsUnique(err, on) {
				t.Errorf("IsUnique(%q) = false, want true", on)
			}
		}
		for _, on := range []string{"other", "mail", "doc_id", "idx_person_email_ci"} {
			if IsUnique(err, on) {
				t.Errorf("IsUnique(%q) = true, want false", on)
			}
		}
		if IsForeignKey(err) {
			t.Error("IsForeignKey = true for a unique violation")
		}
	})

	t.Run("composite columns", func(t *testing.T) {
		_, err := d.ExecContext(ctx, `INSERT INTO person (id, email, doc_id, locale) VALUES (3, 'b@x', 'd1', 'en')`)
		if err == nil {
			t.Fatal("want unique violation")
		}
		for _, on := range []string{"", "doc_id", "locale"} {
			if !IsUnique(err, on) {
				t.Errorf("IsUnique(%q) = false, want true", on)
			}
		}
		if IsUnique(err, "email") {
			t.Error("IsUnique(email) = true, want false")
		}
	})

	t.Run("primary key", func(t *testing.T) {
		_, err := d.ExecContext(ctx, `INSERT INTO person (id, email, doc_id, locale) VALUES (1, 'c@x', 'd3', 'de')`)
		if err == nil {
			t.Fatal("want unique violation")
		}
		if !IsUnique(err, "") || !IsUnique(err, "id") {
			t.Error("primary key violation not recognised")
		}
	})

	// SQLite names an index only when it is built on expressions.
	t.Run("expression index", func(t *testing.T) {
		if _, err := d.ExecContext(ctx, `DROP INDEX idx_person_email`); err != nil {
			t.Fatal(err)
		}
		_, err := d.ExecContext(ctx, `INSERT INTO person (id, email, doc_id, locale) VALUES (4, 'A@X', 'd4', 'en')`)
		if err == nil {
			t.Fatal("want unique violation")
		}
		for _, on := range []string{"", "idx_person_email_ci"} {
			if !IsUnique(err, on) {
				t.Errorf("IsUnique(%q) = false, want true", on)
			}
		}
		if IsUnique(err, "other") {
			t.Error("IsUnique(other) = true, want false")
		}
	})

	t.Run("unrelated errors", func(t *testing.T) {
		if IsUnique(nil, "") || IsUnique(errors.New("UNIQUE constraint failed: person.email"), "") {
			t.Error("non-driver errors must not match")
		}
	})
}

func TestIsForeignKey(t *testing.T) {
	ctx := context.Background()
	d := newTestDB(t)
	for _, q := range []string{
		`CREATE TABLE parent (id INTEGER PRIMARY KEY)`,
		`CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parent(id))`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	_, err := d.ExecContext(ctx, `INSERT INTO child (id, parent_id) VALUES (1, 99)`)
	if err == nil {
		t.Fatal("want foreign key violation")
	}
	if !IsForeignKey(err) {
		t.Error("IsForeignKey = false, want true")
	}
	if IsUnique(err, "") {
		t.Error("IsUnique = true for a foreign key violation")
	}
	if IsForeignKey(nil) || IsForeignKey(errors.New("FOREIGN KEY constraint failed")) {
		t.Error("non-driver errors must not match")
	}
}

// The server translates the words around the key ("Key … already exists."), never the "(cols)=(vals)" part.
func TestPGKeyColumnsAnyLocale(t *testing.T) {
	for _, c := range []struct {
		detail string
		want   []string
	}{
		{`Key (email)=(a@x) already exists.`, []string{"email"}},
		{`Ключ "(email)=(a@x)" уже существует.`, []string{"email"}},
		{`Schlüssel »(email)=(a@x)« existiert bereits.`, []string{"email"}},
		{`Key (doc_id, locale)=(d1, en) already exists.`, []string{"doc_id", "locale"}},
		{`Ключ "(doc_id, locale)=(d1, en)" уже существует.`, []string{"doc_id", "locale"}},
		{`Schlüssel »(doc_id, locale)=(d1, en)« existiert bereits.`, []string{"doc_id", "locale"}},
		{`Key (site_id, lower(name))=(1, x) already exists.`, []string{"site_id", "name"}},
		{`Ключ "(site_id, lower(name))=(1, x)" уже существует.`, []string{"site_id", "name"}},
		{`Schlüssel »(site_id, lower((name)::text))=(1, x)« existiert bereits.`, []string{"site_id", "name"}},
		{`Key ("primary", "a""b")=(t, x) already exists.`, []string{"primary", `a"b`}},
		// A value that looks like a key list does not move the end of the real one.
		{`Key (email)=(x)=(y) already exists.`, []string{"email"}},
		{`no key here`, nil},
		{`Key (email already exists.`, nil},
	} {
		if got := pgKeyColumns(c.detail); !equalStrings(got, c.want) {
			t.Errorf("pgKeyColumns(%q) = %q, want %q", c.detail, got, c.want)
		}
	}
}
