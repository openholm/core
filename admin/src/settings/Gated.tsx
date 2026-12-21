import type { ReactNode } from "react";
import { useRef } from "react";
import { NotFound } from "../shell/Placeholders";
import { useShell } from "../shell/context";

// A settings screen exists for a user only when the site's manifest lists its menu item. sticky: the screen stays
// once it was shown, for an item that leaves the menu by what is done on the screen itself (the last row of the trash).
export function Gated({ item, sticky, children }: { item: string; sticky?: boolean; children: ReactNode }) {
  const { manifest, site } = useShell();
  const granted = manifest.sections.some((s) => s.items.some((i) => i.id === item));
  // The site the screen was shown for: another site starts over, its menu may not have the item.
  const seen = useRef<number | null>(null);
  if (granted) seen.current = site.id;
  return granted || (sticky && seen.current === site.id) ? <>{children}</> : <NotFound />;
}
