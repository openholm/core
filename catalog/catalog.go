package catalog

import (
	"encoding/json"
	"sort"
)

// Schema is a named, labelled schema: a collection, a settings group, a block
// or a content type. Markdown lists it by name and label, JSON in full.
type Schema struct {
	Name   string          `json:"name"`
	Label  string          `json:"label,omitempty"`
	Schema json.RawMessage `json:"schema,omitempty"`
}

// Starter is a theme starter: a page of a type with the blocks it uses.
type Starter struct {
	ID     string   `json:"id"`
	Type   string   `json:"type,omitempty"`
	Blocks []string `json:"blocks,omitempty"`
}

// Facts is what the code gives about a part, as opposed to what its ai.md says.
type Facts struct {
	Requires        map[string]string `json:"requires,omitempty"`
	Optional        map[string]string `json:"optional,omitempty"`
	Presets         map[string]string `json:"presets,omitempty"`
	Permissions     []string          `json:"permissions,omitempty"`
	AdminMenu       []string          `json:"adminMenu,omitempty"`
	Routes          []string          `json:"routes,omitempty"`
	TemplateFuncs   []string          `json:"templateFuncs,omitempty"`
	Commands        []string          `json:"commands,omitempty"`
	MCPTools        []string          `json:"mcpTools,omitempty"`
	Collections     []Schema          `json:"collections,omitempty"`
	Settings        []Schema          `json:"settings,omitempty"`
	Blocks          []Schema          `json:"blocks,omitempty"`
	ContentTypes    []Schema          `json:"contentTypes,omitempty"`
	MenuSlots       []string          `json:"menuSlots,omitempty"`       // themes
	ModuleTemplates []string          `json:"moduleTemplates,omitempty"` // themes
	Starters        []Starter         `json:"starters,omitempty"`        // themes
}

// Part is the core, a module or a theme.
type Part struct {
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description,omitempty"`
	Doc         *Doc     `json:"doc,omitempty"`      // nil: no description
	Problems    []string `json:"problems,omitempty"` // from Parse, or "no ai.md"
	Facts       Facts    `json:"facts"`
}

// Catalog is everything the planner reads about one build.
type Catalog struct {
	Generated string `json:"generated"` // "YYYY-MM-DD HH:mm" UTC, filled by the caller
	Core      Part   `json:"core"`
	Modules   []Part `json:"modules"` // sorted by Name
	Themes    []Part `json:"themes"`  // sorted by Name
}

// NewPart builds a Part from an ai.md. A nil src gives Problems ["no ai.md"]
// and no Doc. A malformed src keeps the problems and drops the Doc, so the
// part is shown as "no description".
func NewPart(name, version, description string, src []byte, k Kind) Part {
	p := Part{Name: name, Version: version, Description: description}
	if src == nil {
		p.Problems = []string{"no ai.md"}
		return p
	}
	doc, problems := Parse(src, k)
	p.Problems = problems
	if len(problems) == 0 {
		p.Doc = &doc
	}
	return p
}

// parts lists the core, the modules and the themes in output order.
func (c Catalog) parts() []Part {
	all := []Part{c.Core}
	all = append(all, sortedParts(c.Modules)...)
	return append(all, sortedParts(c.Themes)...)
}

func sortedParts(in []Part) []Part {
	out := append([]Part(nil), in...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Fits maps every fits word to the sorted names of the parts that use it.
// Parts without a Doc are left out.
func (c Catalog) Fits() map[string][]string {
	out := map[string][]string{}
	for _, p := range c.parts() {
		if p.Doc == nil {
			continue
		}
		for _, w := range p.Doc.Fits {
			out[w] = append(out[w], p.Name)
		}
	}
	for w := range out {
		sort.Strings(out[w])
	}
	return out
}

// Problems lists "<part>: <problem>" for every part, sorted.
func (c Catalog) Problems() []string {
	var out []string
	for _, p := range c.parts() {
		for _, pr := range p.Problems {
			out = append(out, p.Name+": "+pr)
		}
	}
	sort.Strings(out)
	return out
}
