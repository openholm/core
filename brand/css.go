package brand

import (
	"slices"
	"strings"
)

// CSS renders the tokens as three rules that mirror the admin's token sheet. The html[data-theme] selectors
// outweigh its :root / [data-theme] ones, so the rules win whatever the order of the stylesheets.
func CSS(t Tokens) string {
	var sb strings.Builder
	rule(&sb, `html[data-theme="light"], html[data-theme="system"]`, t.Light, "")
	rule(&sb, `html[data-theme="dark"]`, t.Dark, "")
	sb.WriteString("@media (prefers-color-scheme: dark) {\n")
	rule(&sb, `html[data-theme="system"]`, t.Dark, "  ")
	sb.WriteString("}\n")
	return sb.String()
}

func rule(sb *strings.Builder, selector string, set TokenSet, indent string) {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	sb.WriteString(indent + selector + " {\n")
	for _, k := range keys {
		sb.WriteString(indent + "  --openholm-color-" + k + ": " + set[k] + ";\n")
	}
	sb.WriteString(indent + "}\n")
}
