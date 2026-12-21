// Package settings stores the settings groups of the core and the modules: one JSON value per
// site and group, validated against the group's JSON Schema.
package settings

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // the zone database travels with the binary: slim images have none

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"github.com/uptrace/bun"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"openholm.com/core/module"
	"openholm.com/core/site"
)

const timeFormat = "2006-01-02T15:04:05Z"

// ErrUnknownGroup is returned for a group nobody declared.
var ErrUnknownGroup = errors.New("no such settings group")

var groupID = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// group is a declared group with its compiled schema and defaults.
type group struct {
	def      module.SettingsGroup
	schema   *jsonschema.Schema
	defaults map[string]any
}

// Store persists the values of the declared groups.
type Store struct {
	db  *bun.DB
	now func() time.Time

	mu     sync.RWMutex
	groups map[string]*group

	// onSiteChange runs after a save that wrote the site's name, so a cache of sites can drop it.
	onSiteChange func()
}

// OnSiteChange registers fn to run after Put changed a column of core_sites (the site name), which
// the site store caches.
func (s *Store) OnSiteChange(fn func()) { s.onSiteChange = fn }

// NewStore returns a Store over db (core migrations applied) that already knows the core groups.
func NewStore(db *bun.DB, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	s := &Store{db: db, now: now, groups: map[string]*group{}}
	for _, g := range coreGroups() {
		if err := s.Define(g); err != nil {
			panic("settings: bad core group: " + err.Error())
		}
	}
	return s
}

// Define declares a group. A malformed or duplicate id, or a schema that is not a JSON Schema of an
// object, is an error.
func (s *Store) Define(def module.SettingsGroup) error {
	switch {
	case !groupID.MatchString(def.ID):
		return fmt.Errorf("settings group id %q is invalid", def.ID)
	case def.Label == "":
		return fmt.Errorf("settings group %q has no label", def.ID)
	}
	switch def.Scope {
	case "":
		def.Scope = module.ScopeSite
	case module.ScopeSite, module.ScopeInstallation:
	default:
		return fmt.Errorf("settings group %q: unknown scope %q", def.ID, def.Scope)
	}
	if def.Section == "" {
		def.Section = module.SectionSiteGeneral
		if def.Scope == module.ScopeInstallation {
			def.Section = module.SectionWorkspace
		}
	}
	if def.Scope == module.ScopeInstallation && !def.Owner {
		return fmt.Errorf("settings group %q: an installation group must be owner-only (Owner: true)", def.ID)
	}
	g, err := compile(def)
	if err != nil {
		return fmt.Errorf("settings group %q: %w", def.ID, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.groups[def.ID]; dup {
		return fmt.Errorf("settings group %q already registered", def.ID)
	}
	s.groups[def.ID] = g
	return nil
}

func compile(def module.SettingsGroup) (*group, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(def.Schema))
	if err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}
	root, ok := doc.(map[string]any)
	if !ok || root["type"] != "object" {
		return nil, errors.New(`schema: must be an object schema ("type": "object")`)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	const url = "mem:///settings.json"
	if err := c.AddResource(url, doc); err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}
	sch, err := c.Compile(url)
	if err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}
	d, _ := defaultOf(root)
	dm, _ := d.(map[string]any)
	return &group{def: def, schema: sch, defaults: dm}, nil
}

// defaultOf is the value a schema gives before anything is saved: its "default", else for an object the
// defaults of its properties that have one.
func defaultOf(schema map[string]any) (any, bool) {
	if d, ok := schema["default"]; ok {
		return d, true
	}
	if schema["type"] != "object" {
		return nil, false
	}
	props, _ := schema["properties"].(map[string]any)
	out := map[string]any{}
	for k, p := range props {
		if ps, ok := p.(map[string]any); ok {
			if d, ok := defaultOf(ps); ok {
				out[k] = d
			}
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// Groups lists the declared groups by Order, then id.
func (s *Store) Groups() []module.SettingsGroup {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]module.SettingsGroup, 0, len(s.groups))
	for _, g := range s.groups {
		out = append(out, g.def)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Group returns the declaration of a group.
func (s *Store) Group(id string) (module.SettingsGroup, bool) {
	g, ok := s.lookup(id)
	if !ok {
		return module.SettingsGroup{}, false
	}
	return g.def, true
}

func (s *Store) lookup(id string) (*group, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	g, ok := s.groups[id]
	return g, ok
}

// scopeID is the site_id a group's value is kept under: 0 for an installation group.
func (g *group) scopeID(siteID int64) int64 {
	if g.def.Scope == module.ScopeInstallation {
		return 0
	}
	return siteID
}

// Get returns the value of a group on a site: what was saved over the schema's defaults (so a field added
// later has its default), or the defaults alone when nothing was saved. The "general" group's name is the
// site's name.
func (s *Store) Get(ctx context.Context, siteID int64, grp string) (json.RawMessage, error) {
	g, ok := s.lookup(grp)
	if !ok {
		return nil, ErrUnknownGroup
	}
	merged := map[string]json.RawMessage{}
	for k, v := range g.defaults {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("settings: default of %s.%s: %w", grp, k, err)
		}
		merged[k] = raw
	}
	var stored string
	err := s.db.QueryRowContext(ctx, "SELECT value FROM core_settings WHERE site_id = ? AND grp = ?", g.scopeID(siteID), grp).Scan(&stored)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return nil, fmt.Errorf("settings: get %s: %w", grp, err)
	default:
		var over map[string]json.RawMessage
		if err := json.Unmarshal([]byte(stored), &over); err != nil {
			return nil, fmt.Errorf("settings: stored %s is not an object: %w", grp, err)
		}
		for k, v := range over {
			merged[k] = v
		}
	}
	if grp == generalID {
		var name string
		err := s.db.QueryRowContext(ctx, "SELECT name FROM core_sites WHERE id = ?", siteID).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, site.ErrNotFound
		}
		if err != nil {
			return nil, fmt.Errorf("settings: site name: %w", err)
		}
		merged["name"], _ = json.Marshal(name)
	}
	return json.Marshal(merged)
}

// Put validates v against the group's schema and saves it live; by is the user (0: none). A refused value
// is a module.ValidationError whose pointers are inside v. The "general" group's name is written to the
// site, not kept in the settings.
func (s *Store) Put(ctx context.Context, siteID int64, grp string, v json.RawMessage, by int64) error {
	g, ok := s.lookup(grp)
	if !ok {
		return ErrUnknownGroup
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(v))
	if err != nil {
		return module.ValidationError{Errors: []module.FieldError{{Pointer: "", Message: "not valid JSON"}}}
	}
	if errs := pointerErrors(g.schema.Validate(inst)); len(errs) > 0 {
		return module.ValidationError{Errors: errs}
	}
	obj := inst.(map[string]any) // the schema demands an object
	if check := coreChecks[grp]; check != nil {
		if errs := check(obj); len(errs) > 0 {
			return module.ValidationError{Errors: errs}
		}
	}

	var name string
	if grp == generalID {
		if n, ok := obj["name"].(string); ok {
			name = strings.TrimSpace(n)
		}
		delete(obj, "name")
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		return fmt.Errorf("settings: put %s: %w", grp, err)
	}
	if name != "" && s.onSiteChange != nil {
		defer s.onSiteChange() // after the commit
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if name != "" {
			res, err := tx.ExecContext(ctx, "UPDATE core_sites SET name = ? WHERE id = ?", name, siteID)
			if err != nil {
				return fmt.Errorf("settings: site name: %w", err)
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return site.ErrNotFound
			}
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO core_settings (site_id, grp, value, updated_at, updated_by, updated_by_token) VALUES (?, ?, ?, ?, NULLIF(?, 0), NULLIF(?, 0))
			 ON CONFLICT (site_id, grp) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at, updated_by = excluded.updated_by,
			   updated_by_token = excluded.updated_by_token`,
			g.scopeID(siteID), grp, string(raw), s.now().UTC().Format(timeFormat), by, module.ActorFrom(ctx).TokenID)
		if err != nil {
			return fmt.Errorf("settings: put %s: %w", grp, err)
		}
		return nil
	})
}

// pointerErrors turns a jsonschema validation error into one FieldError per violation. It walks the tree of causes
// (as blocks.PointerErrors does): the flat basic output words a violation behind a $ref only as "validation failed".
func pointerErrors(err error) []module.FieldError {
	if err == nil {
		return nil
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return []module.FieldError{{Pointer: "", Message: oneLine(err.Error())}}
	}
	var out []module.FieldError
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		switch e.ErrorKind.(type) {
		case *kind.Schema, *kind.Reference, *kind.Group:
			// Containers only; their causes carry the words.
		default:
			out = append(out, module.FieldError{Pointer: jsonPointer(e.InstanceLocation), Message: oneLine(e.ErrorKind.LocalizedString(schemaPrinter))})
		}
		for _, c := range e.Causes {
			walk(c)
		}
	}
	walk(ve)
	if len(out) == 0 {
		out = []module.FieldError{{Pointer: "", Message: oneLine(ve.Error())}}
	}
	return out
}

// schemaPrinter words the schema violations, in English as the library does.
var schemaPrinter = message.NewPrinter(language.English)

// jsonPointer joins the tokens of an instance location into a JSON pointer ("~" and "/" escaped).
func jsonPointer(tokens []string) string {
	var sb strings.Builder
	for _, tok := range tokens {
		sb.WriteByte('/')
		sb.WriteString(pointerEscaper.Replace(tok))
	}
	return sb.String()
}

var pointerEscaper = strings.NewReplacer("~", "~0", "/", "~1")

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
