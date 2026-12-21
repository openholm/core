// Package catalog reads the ai.md files that describe library modules and
// themes, and builds the catalog an AI planner works from.
package catalog

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Kind tells Parse which rules apply to an ai.md.
type Kind int

const (
	KindModule Kind = iota
	KindTheme
)

// ExtensionPoint is one line under "## Extension points".
type ExtensionPoint struct {
	Mechanism string `json:"mechanism"` // "`forms.submitted` event"
	Size      string `json:"size"`      // "S", "M" or "L"
	Text      string `json:"text"`      // "send each message to a CRM."
}

// Section is one "## " block of the body, in file order.
type Section struct {
	Heading string `json:"heading"`
	Body    string `json:"body"`
}

// Doc is a parsed ai.md.
type Doc struct {
	Fits       []string         `json:"fits"`
	Industries []string         `json:"industries"`
	Character  string           `json:"character,omitempty"` // themes: required; modules: must be empty
	Setup      string           `json:"setup"`               // "S" | "M" | "L"
	Internal   bool             `json:"internal,omitempty"`
	Sections   []Section        `json:"sections"`
	Extensions []ExtensionPoint `json:"extensions"` // empty for "- none"
}

type frontMatter struct {
	Fits       []string `yaml:"fits"`
	Industries []string `yaml:"industries"`
	Character  string   `yaml:"character"`
	Setup      string   `yaml:"setup"`
	Internal   bool     `yaml:"internal"`
}

const (
	extHeading = "Extension points"
	noneLine   = "- none"
)

var (
	kebabRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	// An extension line: the mechanism holds a backticked name (it may be
	// preceded by plain words, as in "Template override `x` in the theme"),
	// then the size in parentheses, a colon and the text.
	extRe      = regexp.MustCompile("^- ([^`]*`[^`]+`[^(]*) \\((S|M|L)\\): (.+)$")
	yamlTypeRe = regexp.MustCompile(` in type catalog\.\S+$`)
	yamlLineRe = regexp.MustCompile(`\bline (\d+)`)
)

// Parse reads an ai.md. It returns every problem found, each worded
// "line N: ..." or "front matter: ...". The Doc holds whatever could be read.
func Parse(src []byte, k Kind) (Doc, []string) {
	var doc Doc

	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	lines := strings.Split(text, "\n")

	if strings.TrimRight(lines[0], " \t") != "---" {
		return doc, []string{"front matter: missing, the file must start with a --- line"}
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimRight(lines[i], " \t") == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return doc, []string{"front matter: not closed, add a --- line after the keys"}
	}

	problems := parseFrontMatter(strings.Join(lines[1:end], "\n"), k, &doc)
	// The body starts on the line after the closing ---.
	return doc, append(problems, parseBody(lines, end+1, k, &doc)...)
}

func parseFrontMatter(raw string, k Kind, doc *Doc) []string {
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, "front matter: "+fmt.Sprintf(format, args...))
	}

	var fm frontMatter
	dec := yaml.NewDecoder(strings.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&fm); err != nil && !errors.Is(err, io.EOF) {
		var te *yaml.TypeError
		if !errors.As(err, &te) {
			add("%s", fileLines(strings.TrimPrefix(err.Error(), "yaml: ")))
			return problems
		}
		// Unknown keys and wrong value types are all listed at once.
		for _, m := range te.Errors {
			add("%s", fileLines(yamlTypeRe.ReplaceAllString(m, "")))
		}
	}
	doc.Fits, doc.Industries = fm.Fits, fm.Industries
	doc.Character, doc.Setup, doc.Internal = strings.TrimSpace(fm.Character), fm.Setup, fm.Internal

	if len(fm.Fits) == 0 {
		add("fits: must not be empty")
	}
	for _, w := range fm.Fits {
		if !kebabRe.MatchString(w) {
			add("fits: %q is not lowercase kebab-case", w)
		}
	}
	if len(fm.Industries) == 0 {
		add("industries: must not be empty")
	}
	for _, w := range fm.Industries {
		if w != "any" && !kebabRe.MatchString(w) {
			add("industries: %q is not lowercase kebab-case or \"any\"", w)
		}
	}
	switch fm.Setup {
	case "S", "M", "L":
	case "":
		add("setup: required, one of S, M, L")
	default:
		add("setup: %q is not one of S, M, L", fm.Setup)
	}
	if k == KindTheme {
		if doc.Character == "" {
			add("character: required for a theme")
		}
	} else if doc.Character != "" {
		add("character: only themes have it")
	}
	return problems
}

// fileLines turns the yaml decoder's "line N", counted from the first line after the opening ---, into the line of
// the file.
func fileLines(msg string) string {
	return yamlLineRe.ReplaceAllStringFunc(msg, func(m string) string {
		n, _ := strconv.Atoi(m[len("line "):])
		return fmt.Sprintf("line %d", n+1)
	})
}

func requiredHeadings(k Kind) []string {
	if k == KindTheme {
		return []string{"For the client", "Gives", "Customisation", "Limits", extHeading}
	}
	return []string{"For the client", "Gives", "Limits", extHeading}
}

// rawSection is a "## " block before its body is checked.
type rawSection struct {
	heading string
	line    int      // 1-based line of the heading
	lines   []string // body lines, the first one on line+1
}

func parseBody(lines []string, from int, k Kind, doc *Doc) []string {
	var problems []string
	addf := func(line int, format string, args ...any) {
		problems = append(problems, fmt.Sprintf("line %d: ", line)+fmt.Sprintf(format, args...))
	}

	var secs []*rawSection
	var cur *rawSection
	for i := from; i < len(lines); i++ {
		l := lines[i]
		if strings.HasPrefix(l, "## ") {
			cur = &rawSection{heading: strings.TrimSpace(l[3:]), line: i + 1}
			secs = append(secs, cur)
			continue
		}
		if cur == nil {
			if strings.TrimSpace(l) != "" {
				addf(i+1, "text before the first \"## \" section")
			}
			continue
		}
		cur.lines = append(cur.lines, l)
	}

	required := requiredHeadings(k)
	isRequired := map[string]bool{}
	for _, h := range required {
		isRequired[h] = true
	}
	seen := map[string]bool{}
	for _, s := range secs {
		body := strings.TrimSpace(strings.Join(s.lines, "\n"))
		doc.Sections = append(doc.Sections, Section{Heading: s.heading, Body: body})
		switch {
		case !isRequired[s.heading]:
			addf(s.line, "unknown section %q", s.heading)
			continue
		case seen[s.heading]:
			addf(s.line, "section %q appears twice", s.heading)
			continue
		}
		seen[s.heading] = true
		if body == "" {
			addf(s.line, "section %q is empty", s.heading)
			continue
		}
		if s.heading == extHeading {
			exts, probs := parseExtensions(s)
			doc.Extensions = exts
			problems = append(problems, probs...)
		}
	}
	for _, h := range required {
		if !seen[h] {
			// A missing section has no line of its own; point at the end of the file.
			addf(len(lines), "missing section \"## %s\"", h)
		}
	}
	return problems
}

func parseExtensions(s *rawSection) ([]ExtensionPoint, []string) {
	var (
		exts     = []ExtensionPoint{} // "- none" gives [] in JSON, not null
		problems []string
		hasNone  bool
		others   int
	)
	for i, l := range s.lines {
		l = strings.TrimRight(l, " \t")
		if l == "" {
			continue
		}
		n := s.line + 1 + i
		if l == noneLine {
			hasNone = true
			continue
		}
		others++
		m := extRe.FindStringSubmatch(l)
		if m == nil {
			problems = append(problems, fmt.Sprintf(
				"line %d: extension point must look like \"- `mechanism` words (S|M|L): what it allows\", or be \"- none\"", n))
			continue
		}
		exts = append(exts, ExtensionPoint{Mechanism: m[1], Size: m[2], Text: m[3]})
	}
	if hasNone && others > 0 {
		problems = append(problems, fmt.Sprintf("line %d: \"- none\" must stand alone under \"## %s\"", s.line, extHeading))
	}
	return exts, problems
}
