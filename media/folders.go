package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/uptrace/bun"

	"openholm.com/core/db"
)

var (
	// ErrExists is a folder or tag name the site has already.
	ErrExists = errors.New("media: name taken")
	// ErrNotEmpty is a folder or tag that still holds files.
	ErrNotEmpty = errors.New("media: not empty")
)

// Group is a folder or a tag of a site's library with how many live files it holds.
type Group struct {
	ID    int64
	Name  string
	Files int
}

// groups names a table of named groups (folders or tags) and how a group's live files are counted.
type groups struct {
	table string
	// files counts the live files of group g.id.
	files string
}

var (
	folderGroups = groups{"core_media_folders", `(SELECT COUNT(*) FROM core_media m WHERE m.folder_id = g.id AND m.trashed_at IS NULL)`}
	tagGroups    = groups{"core_media_tags", `(SELECT COUNT(*) FROM core_media_tag_links l JOIN core_media m ON m.id = l.media_id
		WHERE l.tag_id = g.id AND m.trashed_at IS NULL)`}
)

// groupID returns the id of the site's group named name (equal but for ASCII case), creating it.
//
// A name is unique per site but for ASCII case: SQLite's key is (site_id, name COLLATE NOCASE), Postgres' a unique
// index on (site_id, lower(name)) over a COLLATE "C" column, whose lower() maps ASCII only. No conflict target names
// both, so the insert takes none (the id is the only other key), and the lookup compares lower(name) with the name
// lowered in Go the same way.
func groupID(ctx context.Context, q querier, gs groups, siteID int64, name string) (int64, error) {
	if _, err := q.ExecContext(ctx, `INSERT INTO `+gs.table+` (site_id, name) VALUES (?, ?) ON CONFLICT DO NOTHING`, siteID, name); err != nil {
		return 0, err
	}
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM `+gs.table+` WHERE site_id = ? AND lower(name) = ?`, siteID, asciiLower(name)).Scan(&id)
	return id, err
}

func (s *Store) listGroups(ctx context.Context, gs groups, siteID int64) ([]Group, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT g.id, g.name, `+gs.files+` FROM `+gs.table+` g WHERE g.site_id = ? ORDER BY lower(g.name), g.id`, siteID)
	if err != nil {
		return nil, fmt.Errorf("media: %s: %w", gs.table, err)
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name, &g.Files); err != nil {
			return nil, fmt.Errorf("media: %s: %w", gs.table, err)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (*Store) getGroup(ctx context.Context, q querier, gs groups, siteID, id int64) (Group, error) {
	g := Group{ID: id}
	err := q.QueryRowContext(ctx, `SELECT g.name, `+gs.files+` FROM `+gs.table+` g WHERE g.id = ? AND g.site_id = ?`, id, siteID).Scan(&g.Name, &g.Files)
	if errors.Is(err, sql.ErrNoRows) {
		return Group{}, ErrNotFound
	}
	return g, err
}

// createGroup returns the site's group named name, creating it; a blank name is ErrEmptyName.
func (s *Store) createGroup(ctx context.Context, gs groups, siteID int64, name string) (Group, error) {
	if name = GroupName(name); name == "" {
		return Group{}, ErrEmptyName
	}
	id, err := groupID(ctx, s.db, gs, siteID, name)
	if err != nil {
		return Group{}, fmt.Errorf("media: %s: %w", gs.table, err)
	}
	return s.getGroup(ctx, s.db, gs, siteID, id)
}

// renameGroup renames the site's group id: ErrNotFound, ErrEmptyName, or ErrExists when another has the name.
func (s *Store) renameGroup(ctx context.Context, gs groups, siteID, id int64, name string) (Group, error) {
	if name = GroupName(name); name == "" {
		return Group{}, ErrEmptyName
	}
	res, err := s.db.ExecContext(ctx, `UPDATE `+gs.table+` SET name = ? WHERE id = ? AND site_id = ?`, name, id, siteID)
	if db.IsUnique(err, "name") {
		return Group{}, ErrExists
	}
	if err != nil {
		return Group{}, fmt.Errorf("media: %s: %w", gs.table, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Group{}, ErrNotFound
	}
	return s.getGroup(ctx, s.db, gs, siteID, id)
}

// deleteGroup removes the site's group id when no live file is in it (a trashed one leaves it): ErrNotFound,
// ErrNotEmpty.
func (s *Store) deleteGroup(ctx context.Context, gs groups, siteID, id int64) error {
	return s.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		g, err := s.getGroup(ctx, tx, gs, siteID, id)
		if err != nil {
			return err
		}
		if g.Files > 0 {
			return ErrNotEmpty
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM `+gs.table+` WHERE id = ?`, id)
		return err
	})
}

// Folders lists the site's folders by name with their live files.
func (s *Store) Folders(ctx context.Context, siteID int64) ([]Group, error) {
	return s.listGroups(ctx, folderGroups, siteID)
}

// CreateFolder returns the site's folder named name, creating it (folders are created inline).
func (s *Store) CreateFolder(ctx context.Context, siteID int64, name string) (Group, error) {
	return s.createGroup(ctx, folderGroups, siteID, name)
}

// RenameFolder renames a folder of the site.
func (s *Store) RenameFolder(ctx context.Context, siteID, id int64, name string) (Group, error) {
	return s.renameGroup(ctx, folderGroups, siteID, id, name)
}

// DeleteFolder removes an empty folder of the site.
func (s *Store) DeleteFolder(ctx context.Context, siteID, id int64) error {
	return s.deleteGroup(ctx, folderGroups, siteID, id)
}

// Tags lists the site's tags by name with their live files.
func (s *Store) Tags(ctx context.Context, siteID int64) ([]Group, error) {
	return s.listGroups(ctx, tagGroups, siteID)
}

// RenameTag renames a tag of the site.
func (s *Store) RenameTag(ctx context.Context, siteID, id int64, name string) (Group, error) {
	return s.renameGroup(ctx, tagGroups, siteID, id, name)
}

// DeleteTag removes a tag of the site that no live file has.
func (s *Store) DeleteTag(ctx context.Context, siteID, id int64) error {
	return s.deleteGroup(ctx, tagGroups, siteID, id)
}
