package app

import (
	"context"
	"strings"
	"testing"

	"openholm.com/core/jobs"
	"openholm.com/core/module"
)

// A module's jobs carry its name; Enqueue through the registrar writes a queued row.
func TestRegistrarJob(t *testing.T) {
	ctx := context.Background()
	noop := func(context.Context, jobs.Job) error { return nil }
	var reg module.Registrar
	mod := regMod{"m", func(r module.Registrar) {
		reg = r
		r.Job(jobs.Def{Name: "m.sync", Run: noop})
	}}
	a, err := New(ctx, themeCfg(t), mod)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	if err := a.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reg.Enqueue(ctx, a.db, "m.sync", 1, map[string]int{"n": 1}, ""); err != nil {
		t.Fatal(err)
	}
	var payload, status string
	if err := a.db.QueryRow(`SELECT payload, status FROM core_jobs WHERE name = 'm.sync'`).Scan(&payload, &status); err != nil {
		t.Fatal(err)
	}
	if payload != `{"n":1}` || status != "queued" {
		t.Errorf("row = %s %s", payload, status)
	}

	bad := regMod{"m", func(r module.Registrar) { r.Job(jobs.Def{Name: "other.sync", Run: noop}) }}
	if _, err := New(ctx, themeCfg(t), bad); err == nil || !strings.Contains(err.Error(), `must start with "m."`) {
		t.Errorf("foreign job name: %v", err)
	}
}
