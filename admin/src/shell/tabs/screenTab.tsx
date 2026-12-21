import { Clock, FileText, Trash2 } from "lucide-react";
import type { ReactNode } from "react";
import type { Manifest } from "../context";
import { itemIcon } from "../itemIcons";
import { sectionIcon } from "../Rail";
import { isUnder } from "../railModel";
import { isEditorPath } from "../useFold";

// The Content panel's group icons (SectionPanel): types and module groups a document, workflow a clock, footer the trash.
function groupIcon(group: string | undefined): ReactNode {
  if (group === "workflow") return <Clock size={16} aria-hidden="true" />;
  if (group === "footer") return <Trash2 size={16} aria-hidden="true" />;
  return <FileText size={16} aria-hidden="true" />;
}

// The screen tab of a path: the manifest item that claims it (the longest route the path is under), with that item's
// panel icon, else its Content group's, else its rail section's. Null for a document, or a path no item claims
// (My account, "/", an unknown address): such a path is never the screen tab.
export function screenOf(path: string, manifest: Manifest): { label: string; icon: ReactNode } | null {
  const pathname = path.split("?")[0] ?? path;
  if (isEditorPath(pathname)) return null;
  let best: { label: string; route: string; icon: ReactNode } | null = null;
  for (const section of manifest.sections) {
    for (const item of section.items) {
      if (!isUnder(pathname, item.route) || (best && best.route.length >= item.route.length)) continue;
      const own = itemIcon(item.icon);
      const icon = own ?? (section.id === "content" ? groupIcon(item.group) : sectionIcon(section.area === "main" ? section.id : "settings", 16));
      best = { label: item.label, route: item.route, icon };
    }
  }
  return best && { label: best.label, icon: best.icon };
}
