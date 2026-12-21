import { createContext, useContext } from "react";
import { ShellContext } from "../shell/context";

// Where media fields work: the site, the language of what is edited (alt text is per language), and
// what the user may do. The editor names the entry's language; elsewhere it is the site's default.
export interface MediaScope {
  site: number;
  siteName: string;
  locale: string;
  canUpload: boolean;
  // A "Choose images for <block>" picker shows the document: "<title> · <type>". id: the document's id (a reference
  // field never offers the document itself); none before it is saved.
  doc?: { title: string; type: string; id?: string };
}

export const MediaScopeContext = createContext<Partial<MediaScope> | null>(null);

// The scope from the nearest provider, completed from the shell; null outside both (a form shown alone).
export function useMediaScope(): MediaScope | null {
  const own = useContext(MediaScopeContext);
  const shell = useContext(ShellContext);
  const site = own?.site ?? shell?.site.id;
  if (site === undefined) return null;
  return {
    site,
    siteName: own?.siteName ?? shell?.site.name ?? "",
    locale: own?.locale ?? shell?.manifest.site.defaultLocale ?? "",
    canUpload: own?.canUpload ?? shell?.manifest.permissions.includes("media.upload") ?? false,
    doc: own?.doc,
  };
}

// The name of the block a field sits in ("Gallery"), for "Choose images for Gallery".
export const BlockNameContext = createContext<string | null>(null);

// The upload a drop into the canvas started for a block: its empty media field shows the upload until the file is
// in; Remove takes the block away.
export const PendingUploadContext = createContext<{ id: number; onRemove: () => void } | null>(null);
