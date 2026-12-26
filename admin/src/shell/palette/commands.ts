import type { NavigateFunction } from "react-router";
import { labelText } from "../../content/labels";
import { t } from "../../i18n/t";
import type { Manifest, Me, MeSite } from "../context";
import type { Theme } from "../theme";
import { THEMES } from "../theme";
import { mayCreate } from "../../content/mayCreate";

export interface Command {
  id: string;
  label: string;
  // Its shortcut, shown on the right; only one that really works.
  keys?: string;
  run: () => void;
}

export interface CommandContext {
  manifest: Manifest;
  me: Me;
  site: MeSite;
  lang: string;
  locales: string[];
  setLang: (lang: string) => void;
  setTheme: (theme: Theme) => void;
  navigate: NavigateFunction;
}

// The palette's commands: new documents, another site, another content language, the theme, sign out.
export function commandsFor(c: CommandContext): Command[] {
  const out: Command[] = [];
  const content = c.manifest.sections.find((s) => s.id === "content");
  for (const item of content?.items ?? []) {
    const type = item.route.startsWith("/c/") ? item.route.slice(3) : "";
    const col = c.manifest.collections[type];
    if (col && mayCreate(col, c.manifest.site) && col.kind !== "taxonomy") {
      out.push({ id: `new-${type}`, label: labelText(col, "new", "list.new"), run: () => void c.navigate(`/c/${type}/new`) });
    }
  }
  for (const s of c.me.sites) {
    if (s.id !== c.site.id) out.push({ id: `site-${s.id}`, label: t("palette.switchSite", { site: s.name }), run: () => void c.navigate("/", { state: { site: s.id } }) });
  }
  for (const l of c.locales) {
    if (l !== c.lang) out.push({ id: `lang-${l}`, label: t("palette.switchLang", { lang: l }), run: () => c.setLang(l) });
  }
  for (const theme of THEMES) out.push({ id: `theme-${theme}`, label: t(`theme.${theme}`), run: () => c.setTheme(theme) });
  // Sign out first leaves the screen (it may ask about unsaved changes), as the account menu does.
  out.push({ id: "sign-out", label: t("account.signOut"), run: () => void c.navigate("/", { state: { signOut: true } }) });
  return out;
}
