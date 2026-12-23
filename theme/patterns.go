package theme

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
)

// Pattern is a block pattern (patterns/<id>.json): blocks with placeholder data an editor inserts, as a copy, at the
// cursor of any entry with blocks.
type Pattern struct {
	ID          string // the file name without .json
	Label       string // an admin string key or plain text
	Description string // the menu's sub line, an admin string key or plain text; empty: the admin sums up the blocks
	// Blocks is the ordered JSON array [{"type", "data"}].
	Blocks json.RawMessage
}

// Patterns lists the theme's block patterns by id.
func (t *Theme) Patterns() []Pattern { return append([]Pattern(nil), t.patterns...) }

// loadPatterns reads patterns/*.json (sorted by name, so by id).
func loadPatterns(fsys fs.FS) ([]Pattern, error) {
	files, err := fs.Glob(fsys, "patterns/*.json")
	if err != nil {
		return nil, err
	}
	var out []Pattern
	for _, name := range files {
		id := strings.TrimSuffix(path.Base(name), ".json")
		p, err := readPattern(fsys, name, id)
		if err != nil {
			return nil, fmt.Errorf("pattern %q: %w", id, err)
		}
		out = append(out, p)
	}
	return out, nil
}

func readPattern(fsys fs.FS, name, id string) (Pattern, error) {
	if !SlotName.MatchString(id) {
		return Pattern{}, errors.New("invalid id: use lower-case letters, digits, - and _")
	}
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return Pattern{}, err
	}
	var f struct {
		Label       string          `json:"label"`
		Description string          `json:"description"`
		Blocks      json.RawMessage `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return Pattern{}, err
	}
	if strings.TrimSpace(f.Label) == "" {
		return Pattern{}, errors.New("no label")
	}
	if err := checkBlocks(f.Blocks); err != nil {
		return Pattern{}, err
	}
	return Pattern{ID: id, Label: f.Label, Description: f.Description, Blocks: f.Blocks}, nil
}
