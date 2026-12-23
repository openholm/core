import { Box, FileText, FolderTree, Newspaper, Package, Tag, UserRound } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";

// The panel icons a type may name (module.ItemIcons in the core): Pages use a document and Projects a package, as
// in the design; the rest are ours.
const icons: Record<string, LucideIcon> = {
  file: FileText,
  newspaper: Newspaper,
  package: Package,
  "folder-tree": FolderTree,
  tag: Tag,
  user: UserRound,
  box: Box,
};

// itemIcon is the icon an item names, or undefined for none or an unknown name (the group's own icon shows then).
export function itemIcon(name: string | undefined): ReactNode | undefined {
  const Icon = name === undefined ? undefined : icons[name];
  return Icon && <Icon size={16} aria-hidden="true" />;
}
