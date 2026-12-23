package theme

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
)

// Starter is a page starter (starters/<id>.json): blocks with placeholder data an editor inserts into an empty
// draft of a content type.
type Starter struct {
	ID    string // the file name without .json
	Label string // an admin string key or plain text
	Type  string // the content type it applies to: "pages.page"
	// Blocks is the ordered JSON array [{"type", "data"}].
	Blocks json.RawMessage
}

// Starters lists the theme's page starters by id.
func (t *Theme) Starters() []Starter { return append([]Starter(nil), t.starters...) }

// loadStarters reads starters/*.json (sorted by name, so by id).
func loadStarters(fsys fs.FS) ([]Starter, error) {
	files, err := fs.Glob(fsys, "starters/*.json")
	if err != nil {
		return nil, err
	}
	var out []Starter
	for _, name := range files {
		id := strings.TrimSuffix(path.Base(name), ".json")
		s, err := readStarter(fsys, name, id)
		if err != nil {
			return nil, fmt.Errorf("starter %q: %w", id, err)
		}
		out = append(out, s)
	}
	return out, nil
}

func readStarter(fsys fs.FS, name, id string) (Starter, error) {
	if !SlotName.MatchString(id) {
		return Starter{}, errors.New("invalid id: use lower-case letters, digits, - and _")
	}
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return Starter{}, err
	}
	var f struct {
		Label  string          `json:"label"`
		Type   string          `json:"type"`
		Blocks json.RawMessage `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return Starter{}, err
	}
	switch {
	case strings.TrimSpace(f.Label) == "":
		return Starter{}, errors.New("no label")
	case strings.TrimSpace(f.Type) == "":
		return Starter{}, errors.New("no content type")
	}
	if err := checkBlocks(f.Blocks); err != nil {
		return Starter{}, err
	}
	return Starter{ID: id, Label: f.Label, Type: f.Type, Blocks: f.Blocks}, nil
}

// checkBlocks checks the blocks of a starter or pattern: an array of {type, data}, each with a type.
func checkBlocks(raw json.RawMessage) error {
	var bs []struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("[")) || json.Unmarshal(raw, &bs) != nil {
		return errors.New("blocks must be an array of {type, data}")
	}
	for i, b := range bs {
		if b.Type == "" {
			return fmt.Errorf("block %d has no type", i)
		}
	}
	return nil
}
