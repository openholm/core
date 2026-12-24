// Renders brand tokens as the three rules core/brand/css.go writes, byte for byte. The html[data-theme] selectors
// outweigh tokens.css's :root / [data-theme] ones, so the rules win whatever the order of the stylesheets.
export function tokensCss(light: Record<string, string>, dark: Record<string, string>): string {
  return (
    rule('html[data-theme="light"], html[data-theme="system"]', light, "") +
    rule('html[data-theme="dark"]', dark, "") +
    "@media (prefers-color-scheme: dark) {\n" +
    rule('html[data-theme="system"]', dark, "  ") +
    "}\n"
  );
}

function rule(selector: string, set: Record<string, string>, indent: string): string {
  let out = indent + selector + " {\n";
  for (const key of Object.keys(set).sort()) {
    out += indent + "  --openholm-color-" + key + ": " + set[key] + ";\n";
  }
  return out + indent + "}\n";
}
