package theme

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"
)

// blockTypeName is the shape of a block type name (the blocks module's rule).
var blockTypeName = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

// Block is a theme block: blocks/<type>.schema.json ({"label", "icon", "group", "schema"}) with the template
// block/<type>. Icon and group are checked by the blocks module (module.BlockIcons, module.BlockGroups).
type Block struct {
	Type, Label string
	Icon, Group string
	Schema      json.RawMessage
}

// Blocks lists the theme's blocks by type. A blocks/<type>.html without a schema overrides a module block's
// template and is not listed.
func (t *Theme) Blocks() []Block { return append([]Block(nil), t.blocks...) }

// loadBlocks reads blocks/*.schema.json (sorted by name, so by type); has tells whether a template is defined.
func loadBlocks(fsys fs.FS, has func(string) bool) ([]Block, error) {
	files, err := fs.Glob(fsys, "blocks/*.schema.json")
	if err != nil {
		return nil, err
	}
	var out []Block
	for _, name := range files {
		typ := strings.TrimSuffix(path.Base(name), ".schema.json")
		b, err := readBlock(fsys, name, typ, has)
		if err != nil {
			return nil, fmt.Errorf("theme block %q: %w", typ, err)
		}
		out = append(out, b)
	}
	return out, nil
}

func readBlock(fsys fs.FS, name, typ string, has func(string) bool) (Block, error) {
	if !blockTypeName.MatchString(typ) {
		return Block{}, errors.New("invalid type name: use lower-case letters, digits, - and _")
	}
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return Block{}, err
	}
	var f struct {
		Label  string          `json:"label"`
		Icon   string          `json:"icon"`
		Group  string          `json:"group"`
		Schema json.RawMessage `json:"schema"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return Block{}, err
	}
	if !bytes.HasPrefix(bytes.TrimSpace(f.Schema), []byte("{")) {
		return Block{}, errors.New("schema must be a JSON object")
	}
	if !has("block/" + typ) {
		return Block{}, fmt.Errorf("no template %q (define it in blocks/%s.html)", "block/"+typ, typ)
	}
	if strings.TrimSpace(f.Label) == "" {
		f.Label = typ
	}
	return Block{Type: typ, Label: f.Label, Icon: f.Icon, Group: f.Group, Schema: f.Schema}, nil
}
