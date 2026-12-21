// Package menus keeps the site menus: one tree of items per site and theme slot, at most three levels
// deep. Saving goes live at once; menus have no drafts.
package menus

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
	"openholm.com/core/module"
	"openholm.com/core/site"
	"openholm.com/core/theme"
)

// PermEdit lets a role edit the site menus, "Show in menu" included.
const PermEdit = "menus.edit"

// MaxDepth is how many levels a menu has at most.
const MaxDepth = 3

// MaxLabel is the longest label, in characters.
const MaxLabel = 200

// Item kinds. A page item follows the document into every language; a link item is a path or URL as typed.
const (
	KindPage = "page"
	KindLink = "link"
)

const timeFormat = "2006-01-02T15:04:05Z"

// Item is one menu item.
type Item struct {
	// ID is the stored id. In Save, a new item has a negative id (or 0 when no item names it as parent).
	ID     int64
	Slot   string // set on read
	Parent int64  // 0: top level
	Weight int    // siblings sort by ascending weight, then label
	Kind   string
	Type   string // page: the content type ("pages.page")
	Doc    string // page: the document id
	URL    string // link: "/path" or "https://…"
	// Labels per locale. A page item without one shows the entry's title.
	Labels map[string]string
	Hidden bool
	// Children is filled by Tree.
	Children []Item
}

// Placement is where "Show in menu" puts a page; an empty Slot takes it out of the menus.
type Placement struct {
	Slot   string
	Parent int64 // an item of the same slot; 0: top level
	Weight int
	Label  string // in the entry's locale; empty: the title
}

// ErrBadSlot is a slot name that is not ^[a-z][a-z0-9_-]*$.
var ErrBadSlot = errors.New("menus: bad slot name")

// ErrChanged is a save over a version of the slot that is no longer the stored one.
var ErrChanged = errors.New("menus: the menu changed meanwhile")

var typeName = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)

// Store keeps the menu items.
type Store struct {
	db  *bun.DB
	now func() time.Time
}

// NewStore returns a Store over db (core migrations applied).
func NewStore(db *bun.DB, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{db: db, now: now}
}

const columns = `id, slot, COALESCE(parent_id, 0), weight, kind, target_type, target_doc, url, labels, hidden`

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func scanItems(ctx context.Context, q querier, where string, args ...any) ([]Item, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+columns+` FROM core_menu_items WHERE `+where+` ORDER BY weight, id`, args...)
	if err != nil {
		return nil, fmt.Errorf("menus: read: %w", err)
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		var it Item
		var labels string
		if err := rows.Scan(&it.ID, &it.Slot, &it.Parent, &it.Weight, &it.Kind, &it.Type, &it.Doc, &it.URL, &labels, &it.Hidden); err != nil {
			return nil, fmt.Errorf("menus: read: %w", err)
		}
		if err := json.Unmarshal([]byte(labels), &it.Labels); err != nil {
			return nil, fmt.Errorf("menus: labels of item %d: %w", it.ID, err)
		}
		if it.Labels == nil {
			it.Labels = map[string]string{}
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// Tree returns the slot's items as a tree: top-level items with their Children, siblings by weight then id.
func (s *Store) Tree(ctx context.Context, siteID int64, slot string) ([]Item, error) {
	all, err := scanItems(ctx, s.db, `site_id = ? AND slot = ?`, siteID, slot)
	if err != nil {
		return nil, err
	}
	return nest(all), nil
}

// Items returns the slot's items flat, each parent before its children (depth first), siblings by weight then id.
func (s *Store) Items(ctx context.Context, siteID int64, slot string) ([]Item, error) {
	items, _, err := s.ItemsVersion(ctx, siteID, slot)
	return items, err
}

// ItemsVersion is Items with the slot's Version, both from one read of the stored rows (the version covers rows the
// tree leaves out, as SaveIf's check does).
func (s *Store) ItemsVersion(ctx context.Context, siteID int64, slot string) ([]Item, string, error) {
	all, err := scanItems(ctx, s.db, `site_id = ? AND slot = ?`, siteID, slot)
	if err != nil {
		return nil, "", err
	}
	out := []Item{}
	var walk func([]Item)
	walk = func(items []Item) {
		for _, it := range items {
			kids := it.Children
			it.Children = nil
			out = append(out, it)
			walk(kids)
		}
	}
	walk(nest(all))
	return out, Version(all), nil
}

// nest builds the tree of items sorted by weight and id; an item whose parent is missing is left out.
func nest(all []Item) []Item {
	kids := map[int64][]Item{}
	for _, it := range all {
		kids[it.Parent] = append(kids[it.Parent], it)
	}
	var build func(parent int64, depth int) []Item
	build = func(parent int64, depth int) []Item {
		if depth > MaxDepth {
			return nil
		}
		var out []Item
		for _, it := range kids[parent] {
			it.Children = build(it.ID, depth+1)
			out = append(out, it)
		}
		return out
	}
	return build(0, 1)
}

// Slots lists, sorted, the slots of the site that hold items.
func (s *Store) Slots(ctx context.Context, siteID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT slot FROM core_menu_items WHERE site_id = ? ORDER BY slot`, siteID)
	if err != nil {
		return nil, fmt.Errorf("menus: slots: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var slot string
		if err := rows.Scan(&slot); err != nil {
			return nil, fmt.Errorf("menus: slots: %w", err)
		}
		out = append(out, slot)
	}
	return out, rows.Err()
}

// Save replaces every item of the slot with items, in one transaction. An item keeps its id when it has one of the
// slot's current ids; a negative id is a new item other items may name as parent. Refused input is a
// module.ValidationError with pointers into {"items": […]}: depth over MaxDepth, a loop, an unknown parent or id,
// a link that is not a path or an https URL, a link without a label.
func (s *Store) Save(ctx context.Context, siteID int64, slot string, items []Item, by int64) error {
	return s.SaveIf(ctx, siteID, slot, "", items, by)
}

// SaveIf is Save when the slot's stored items still have the Version expect (ErrChanged otherwise); an empty
// expect skips the check. The menu editor saves the whole slot, so it must not drop what "Show in menu" did meanwhile.
func (s *Store) SaveIf(ctx context.Context, siteID int64, slot, expect string, items []Item, by int64) error {
	if !theme.SlotName.MatchString(slot) {
		return ErrBadSlot
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		current, err := scanItems(ctx, tx, `site_id = ? AND slot = ?`, siteID, slot)
		if err != nil {
			return err
		}
		if expect != "" && Version(current) != expect {
			return ErrChanged
		}
		known := map[int64]bool{}
		for _, it := range current {
			known[it.ID] = true
		}
		if errs := check(items, known); len(errs) > 0 {
			return module.ValidationError{Errors: errs}
		}
		// Kept ids are written as they are: the id sequence must be past them before a new item takes the next one.
		if err := db.SyncIdentity(ctx, tx, "core_menu_items"); err != nil {
			return fmt.Errorf("menus: save: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM core_menu_items WHERE site_id = ? AND slot = ?`, siteID, slot); err != nil {
			return fmt.Errorf("menus: save: %w", err)
		}
		// Parents first, so every parent_id exists when its child is written.
		ids := map[int64]int64{} // id in items → stored id
		order := byDepth(items)
		for _, i := range order {
			it := items[i]
			it.Parent = ids[it.Parent]
			id, err := s.insert(ctx, tx, siteID, slot, it, by)
			if err != nil {
				return err
			}
			if it.ID != 0 {
				ids[it.ID] = id
			}
		}
		return nil
	})
}

// Version names the stored state of a slot's items (as Items or Tree read them): it changes with any change to
// an item, an added or a removed one.
func Version(items []Item) string {
	type row struct {
		ID, Parent           int64
		Weight               int
		Kind, Type, Doc, URL string
		Labels               map[string]string
		Hidden               bool
	}
	rows := make([]row, len(items))
	for i, it := range items {
		rows[i] = row{it.ID, it.Parent, it.Weight, it.Kind, it.Type, it.Doc, it.URL, it.Labels, it.Hidden}
	}
	slices.SortFunc(rows, func(a, b row) int { return cmp.Compare(a.ID, b.ID) })
	raw, _ := json.Marshal(rows) // map keys marshal sorted
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

// byDepth returns the indexes of items, parents before children (items are checked: no loops).
func byDepth(items []Item) []int {
	parent := map[int64]int64{}
	for _, it := range items {
		if it.ID != 0 {
			parent[it.ID] = it.Parent
		}
	}
	order := make([]int, len(items))
	ds := make([]int, len(items))
	for i, it := range items {
		order[i] = i
		for p := it.Parent; p != 0 && ds[i] <= MaxDepth; p = parent[p] {
			ds[i]++
		}
	}
	sort.SliceStable(order, func(a, b int) bool { return ds[order[a]] < ds[order[b]] })
	return order
}

// insert writes it (with its id when positive) and returns the stored id.
func (s *Store) insert(ctx context.Context, tx bun.Tx, siteID int64, slot string, it Item, by int64) (int64, error) {
	labels, err := json.Marshal(cleanLabels(it.Labels))
	if err != nil {
		return 0, err
	}
	var parent any
	if it.Parent != 0 {
		parent = it.Parent
	}
	typ, doc, u := it.Type, it.Doc, it.URL
	if it.Kind == KindPage {
		u = ""
	} else {
		typ, doc = "", ""
	}
	// The id column is written only for a kept id: a new item takes the database's own next id.
	cols, marks := "", ""
	args := []any{siteID, slot, parent, it.Weight, it.Kind, typ, doc, u, string(labels), it.Hidden, s.stamp(), by,
		module.ActorFrom(ctx).TokenID}
	if it.ID > 0 {
		cols, marks = "id, ", "?, "
		args = append([]any{it.ID}, args...)
	}
	var id int64
	err = tx.QueryRowContext(ctx,
		`INSERT INTO core_menu_items (`+cols+`site_id, slot, parent_id, weight, kind, target_type, target_doc, url, labels, hidden, updated_at, updated_by, updated_by_token)
		 VALUES (`+marks+`?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, 0), NULLIF(?, 0)) RETURNING id`, args...).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("menus: save: %w", err)
	}
	return id, nil
}

func (s *Store) stamp() string { return s.now().UTC().Format(timeFormat) }

// cleanLabels drops empty labels and trims the rest.
func cleanLabels(in map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out[k] = v
		}
	}
	return out
}

// check validates a slot's items; known are the slot's current ids.
func check(items []Item, known map[int64]bool) []module.FieldError {
	var errs []module.FieldError
	add := func(i int, field, msg string) {
		errs = append(errs, module.FieldError{Pointer: "/items/" + strconv.Itoa(i) + "/" + field, Message: msg})
	}
	byID := map[int64]int{}
	for i, it := range items {
		switch {
		case it.ID == 0:
		case it.ID > 0 && !known[it.ID]:
			add(i, "id", "no such item in this menu")
			continue
		default:
			if _, dup := byID[it.ID]; dup {
				add(i, "id", "two items have this id")
				continue
			}
		}
		if it.ID != 0 {
			byID[it.ID] = i
		}
	}
	for i, it := range items {
		switch it.Kind {
		case KindPage:
			if !typeName.MatchString(it.Type) {
				add(i, "type", "a page item needs the content type")
			}
			if strings.TrimSpace(it.Doc) == "" {
				add(i, "doc", "a page item needs the page")
			}
		case KindLink:
			if msg := checkURL(it.URL); msg != "" {
				add(i, "url", msg)
			}
			if len(cleanLabels(it.Labels)) == 0 {
				add(i, "labels", "a link needs a label")
			}
		default:
			add(i, "kind", `the kind is "page" or "link"`)
		}
		for code, label := range it.Labels {
			if site.CheckLocale(code) != nil {
				add(i, "labels/"+code, "not a language code")
			} else if utf8.RuneCountInString(strings.TrimSpace(label)) > MaxLabel {
				add(i, "labels/"+code, fmt.Sprintf("at most %d characters", MaxLabel))
			}
		}
		if it.Parent == 0 {
			continue
		}
		if _, ok := byID[it.Parent]; !ok {
			add(i, "parent", "no such item in this menu")
			continue
		}
		// Walk up: a loop comes back to an item already seen; the walk's length is the depth.
		seen := map[int64]bool{it.ID: true}
		depth := 1
		for p := it.Parent; p != 0; depth++ {
			j, ok := byID[p]
			if !ok {
				break // reported on the item that names it
			}
			if seen[p] {
				add(i, "parent", "an item cannot be inside itself")
				depth = 0
				break
			}
			seen[p] = true
			p = items[j].Parent
		}
		if depth > MaxDepth {
			add(i, "parent", fmt.Sprintf("menus go at most %d levels deep", MaxDepth))
		}
	}
	return errs
}

// checkURL returns why u is not a link target ("" when it is): a path ("/files/cv.pdf") or an https URL.
func checkURL(u string) string {
	const msg = "a path starting with / or an https:// address"
	if u == "" || strings.IndexFunc(u, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return msg
	}
	if strings.HasPrefix(u, "/") {
		if strings.HasPrefix(u, "//") || strings.HasPrefix(u, "/\\") {
			return msg // another host
		}
		return ""
	}
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "https" || p.Hostname() == "" || p.User != nil {
		return msg
	}
	return ""
}

// PageItem is the item that points to the document (the oldest one when there are several); ok is false when the
// page is in no menu.
func (s *Store) PageItem(ctx context.Context, siteID int64, typ, doc string) (Item, bool, error) {
	return pageItem(ctx, s.db, siteID, typ, doc)
}

func pageItem(ctx context.Context, q querier, siteID int64, typ, doc string) (Item, bool, error) {
	items, err := scanItems(ctx, q, `site_id = ? AND kind = 'page' AND target_type = ? AND target_doc = ? AND id =
		(SELECT MIN(id) FROM core_menu_items WHERE site_id = ? AND kind = 'page' AND target_type = ? AND target_doc = ?)`,
		siteID, typ, doc, siteID, typ, doc)
	if err != nil || len(items) == 0 {
		return Item{}, false, err
	}
	return items[0], true, nil
}

// SetPageItem is "Show in menu": it creates or updates the item that points to the document, with the label for
// locale, or (empty Slot) takes the page out of the menus, its children moving up to its place. A move takes the
// item's children along. Refused input is a module.ValidationError at /slot, /parent or /label.
func (s *Store) SetPageItem(ctx context.Context, siteID int64, typ, doc, locale string, p Placement, by int64) error {
	if p.Slot != "" && !theme.SlotName.MatchString(p.Slot) {
		return invalid("/slot", "no such menu")
	}
	label := strings.TrimSpace(p.Label)
	if utf8.RuneCountInString(label) > MaxLabel {
		return invalid("/label", fmt.Sprintf("at most %d characters", MaxLabel))
	}
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		cur, exists, err := pageItem(ctx, tx, siteID, typ, doc)
		if err != nil {
			return err
		}
		if p.Slot == "" {
			if !exists {
				return nil
			}
			return s.remove(ctx, tx, cur)
		}

		// The subtree that moves with the item, and how many levels it spans.
		var subtree []int64
		height := 1
		if exists {
			old, err := scanItems(ctx, tx, `site_id = ? AND slot = ?`, siteID, cur.Slot)
			if err != nil {
				return err
			}
			subtree, height = below(old, cur.ID)
		}
		level := 1
		if p.Parent != 0 {
			target, err := scanItems(ctx, tx, `site_id = ? AND slot = ?`, siteID, p.Slot)
			if err != nil {
				return err
			}
			parents := map[int64]int64{}
			for _, it := range target {
				parents[it.ID] = it.Parent
			}
			if _, ok := parents[p.Parent]; !ok {
				return invalid("/parent", "no such item in this menu")
			}
			for q := p.Parent; q != 0; q = parents[q] {
				if exists && q == cur.ID {
					return invalid("/parent", "an item cannot be inside itself")
				}
				level++
			}
		}
		if level+height-1 > MaxDepth {
			return invalid("/parent", fmt.Sprintf("menus go at most %d levels deep", MaxDepth))
		}

		labels := map[string]string{}
		if exists {
			labels = cur.Labels
		}
		if label == "" {
			delete(labels, locale)
		} else {
			labels[locale] = label
		}
		raw, _ := json.Marshal(labels)
		var parent any
		if p.Parent != 0 {
			parent = p.Parent
		}
		if !exists {
			_, err := tx.ExecContext(ctx,
				`INSERT INTO core_menu_items (site_id, slot, parent_id, weight, kind, target_type, target_doc, labels, updated_at, updated_by, updated_by_token)
				 VALUES (?, ?, ?, ?, 'page', ?, ?, ?, ?, NULLIF(?, 0), NULLIF(?, 0))`,
				siteID, p.Slot, parent, p.Weight, typ, doc, string(raw), s.stamp(), by, module.ActorFrom(ctx).TokenID)
			if err != nil {
				return fmt.Errorf("menus: show in menu: %w", err)
			}
			return nil
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE core_menu_items SET slot = ?, parent_id = ?, weight = ?, labels = ?, updated_at = ?, updated_by = NULLIF(?, 0),
			   updated_by_token = NULLIF(?, 0)
			 WHERE id = ?`, p.Slot, parent, p.Weight, string(raw), s.stamp(), by, module.ActorFrom(ctx).TokenID, cur.ID); err != nil {
			return fmt.Errorf("menus: show in menu: %w", err)
		}
		for _, id := range subtree {
			if _, err := tx.ExecContext(ctx, `UPDATE core_menu_items SET slot = ? WHERE id = ?`, p.Slot, id); err != nil {
				return fmt.Errorf("menus: show in menu: %w", err)
			}
		}
		return nil
	})
}

// remove deletes it; its children take its place.
func (s *Store) remove(ctx context.Context, tx bun.Tx, it Item) error {
	var parent any
	if it.Parent != 0 {
		parent = it.Parent
	}
	if _, err := tx.ExecContext(ctx, `UPDATE core_menu_items SET parent_id = ? WHERE parent_id = ?`, parent, it.ID); err != nil {
		return fmt.Errorf("menus: remove: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM core_menu_items WHERE id = ?`, it.ID); err != nil {
		return fmt.Errorf("menus: remove: %w", err)
	}
	return nil
}

// below returns the ids under id (any depth) and the levels the subtree spans, id's own level counted.
func below(items []Item, id int64) ([]int64, int) {
	kids := map[int64][]int64{}
	for _, it := range items {
		kids[it.Parent] = append(kids[it.Parent], it.ID)
	}
	var ids []int64
	var walk func(id int64, depth int) int
	walk = func(id int64, depth int) int {
		h := depth
		if depth > MaxDepth+1 {
			return h // stored data is never deeper; a guard against a loop
		}
		for _, k := range kids[id] {
			ids = append(ids, k)
			h = max(h, walk(k, depth+1))
		}
		return h
	}
	h := walk(id, 1)
	return ids, h
}

func invalid(ptr, msg string) error {
	return module.ValidationError{Errors: []module.FieldError{{Pointer: ptr, Message: msg}}}
}
