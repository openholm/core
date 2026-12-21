import type { Manifest } from "./context";

export type Sections = Manifest["sections"];
export type Section = Sections[number];
export type Item = Section["items"][number];

// One entry of the icon rail: a main section of the manifest, or Settings for the site and workspace sections.
export interface RailEntry {
  id: string;
  label: string;
  route: string;
  items: Item[];
  // The module groups of the section's panel (Content), in order.
  groups?: { id: string; label: string }[];
  settings?: true;
}

// The id of the rail's Settings entry; no manifest section uses it.
export const SETTINGS = "settings";

export const isUnder = (path: string, route: string) => path === route || path.startsWith(route + "/");

// A term list (/t/<type>) stays marked while one of its terms is open in the editor (/c/<type>/…).
export const editedUnder = (path: string, route: string) => route.startsWith("/t/") && isUnder(path, `/c/${route.slice(3)}`);

// Settings mode: any /settings screen, or one that a non-main item opens (a module's item may live elsewhere).
export function inSettingsMode(path: string, sections: Sections): boolean {
  if (path === "/settings" || path.startsWith("/settings/")) return true;
  return sections.some((s) => s.area !== "main" && s.items.some((i) => isUnder(path, i.route)));
}

// The rail's entries: each main section with items, in the manifest's order, then Settings when any site or
// workspace item is there (it opens the first of them).
export function railSections(sections: Sections): RailEntry[] {
  const filled = sections.filter((s) => s.items.length > 0);
  const out: RailEntry[] = filled
    .filter((s) => s.area === "main")
    .map((s) => ({ id: s.id, label: s.label, route: s.items[0]!.route, items: s.items, ...(s.groups ? { groups: s.groups } : {}) }));
  const first = filled.find((s) => s.area !== "main")?.items[0];
  if (first) out.push({ id: SETTINGS, label: "", route: first.route, items: [], settings: true });
  return out;
}

// The entry the path belongs to: Settings in settings mode, else the main section holding the item the path is
// under; none for a path no item claims (My account, an unknown address).
export function activeRail(path: string, sections: Sections): string | undefined {
  if (inSettingsMode(path, sections)) return SETTINGS;
  return sections.find((s) => s.area === "main" && s.items.some((i) => isUnder(path, i.route) || editedUnder(path, i.route)))?.id;
}
