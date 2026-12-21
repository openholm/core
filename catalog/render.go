package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

const sizeScale = "" +
	"- `S` = configuration in the admin or a few lines of template, up to about half a day\n" +
	"- `M` = about one to two days, some code (an adapter, a template set) or heavy configuration\n" +
	"- `L` = several days, a substantial piece of code in the client's repo\n"

// internalMark follows the name of a part whose ai.md says internal: true.
const internalMark = " (internal)"

// Markdown renders the catalog as one document: header, size scale, core,
// modules and themes (alphabetical), then the fits index.
func (c Catalog) Markdown() []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "# openholm catalog\n\nGenerated: %s\n\n", c.Generated)

	b.WriteString("| Part | Version |\n|------|---------|\n")
	internal := map[string]bool{}
	for _, p := range c.parts() {
		name := p.Name
		if p.Doc != nil && p.Doc.Internal {
			internal[p.Name] = true
			name += internalMark
		}
		fmt.Fprintf(&b, "| %s | %s |\n", name, p.Version)
	}

	b.WriteString("\n## Size scale\n\n" + sizeScale + "\n")

	// Every part ends with a blank line, so headings need no leading one.
	b.WriteString("## Core\n")
	writePart(&b, c.Core)

	b.WriteString("## Modules\n")
	for _, p := range sortedParts(c.Modules) {
		writePart(&b, p)
	}
	if len(c.Modules) == 0 {
		b.WriteString("\n")
	}

	b.WriteString("## Themes\n")
	for _, p := range sortedParts(c.Themes) {
		writePart(&b, p)
	}
	if len(c.Themes) == 0 {
		b.WriteString("\n")
	}

	b.WriteString("## Fits index\n\n")
	fits := c.Fits()
	words := make([]string, 0, len(fits))
	for w := range fits {
		words = append(words, w)
	}
	sort.Strings(words)
	for _, w := range words {
		names := make([]string, len(fits[w]))
		for i, n := range fits[w] {
			names[i] = n
			if internal[n] {
				names[i] += internalMark
			}
		}
		fmt.Fprintf(&b, "- `%s`: %s\n", w, strings.Join(names, ", "))
	}
	return b.Bytes()
}

// JSON renders the same data as Markdown, structured and indented.
func (c Catalog) JSON() ([]byte, error) {
	out, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func writePart(b *bytes.Buffer, p Part) {
	fmt.Fprintf(b, "\n### %s %s", p.Name, p.Version)
	if p.Doc != nil && p.Doc.Internal {
		b.WriteString(internalMark)
	}
	b.WriteString("\n\n")
	if p.Description != "" {
		b.WriteString(p.Description + "\n\n")
	}

	if p.Doc == nil {
		b.WriteString("_no description_\n\n")
	} else {
		writeMeta(b, p.Doc)
		for _, s := range p.Doc.Sections {
			fmt.Fprintf(b, "#### %s\n\n%s\n\n", s.Heading, s.Body)
		}
	}
	writeFacts(b, p.Facts)
}

// writeMeta prints the front matter of a Doc as one compact list.
func writeMeta(b *bytes.Buffer, d *Doc) {
	var lines []string
	if len(d.Fits) > 0 {
		lines = append(lines, "Fits: "+strings.Join(d.Fits, ", "))
	}
	if len(d.Industries) > 0 {
		lines = append(lines, "Industries: "+strings.Join(d.Industries, ", "))
	}
	if d.Character != "" {
		lines = append(lines, "Character: "+d.Character)
	}
	if d.Setup != "" {
		lines = append(lines, "Setup: "+d.Setup)
	}
	for _, l := range lines {
		b.WriteString("- " + l + "\n")
	}
	if len(lines) > 0 {
		b.WriteString("\n")
	}
}

func writeFacts(b *bytes.Buffer, f Facts) {
	var lines []string
	add := func(label string, items []string) {
		if len(items) > 0 {
			lines = append(lines, label+": "+strings.Join(items, ", "))
		}
	}
	schemas := func(label string, in []Schema) {
		var items []string
		for _, s := range in {
			if s.Label != "" && s.Label != s.Name { // a label equal to the name adds nothing
				items = append(items, fmt.Sprintf("%s (%s)", s.Name, s.Label))
			} else {
				items = append(items, s.Name)
			}
		}
		add(label, items)
	}

	add("Requires", versions(f.Requires))
	add("Optional", versions(f.Optional))
	add("Presets", versions(f.Presets))
	add("Permissions", f.Permissions)
	add("Admin menu", f.AdminMenu)
	add("Routes", f.Routes)
	add("Template funcs", f.TemplateFuncs)
	add("Commands", f.Commands)
	add("MCP tools", f.MCPTools)
	schemas("Collections", f.Collections)
	schemas("Settings", f.Settings)
	schemas("Blocks", f.Blocks)
	schemas("Content types", f.ContentTypes)
	add("Menu slots", f.MenuSlots)
	add("Module templates", f.ModuleTemplates)
	var starters []string
	for _, s := range f.Starters {
		item := s.ID
		if s.Type != "" {
			item += " (" + s.Type + ")"
		}
		if len(s.Blocks) > 0 {
			item += ": " + strings.Join(s.Blocks, " + ")
		}
		starters = append(starters, item)
	}
	add("Starters", starters)

	if len(lines) == 0 {
		return
	}
	b.WriteString("#### Facts\n\n")
	for _, l := range lines {
		b.WriteString("- " + l + "\n")
	}
	b.WriteString("\n")
}

// versions turns a name → value map into sorted "name value" items.
func versions(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		if v == "" {
			out = append(out, k)
		} else {
			out = append(out, k+" "+v)
		}
	}
	sort.Strings(out)
	return out
}
