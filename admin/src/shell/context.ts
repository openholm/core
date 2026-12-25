import { createContext, useContext } from "react";
import type { components } from "../api/schema";

export type Me = components["schemas"]["Me"];
export type MeSite = components["schemas"]["MeSite"];
export type Manifest = components["schemas"]["Manifest"];

// What every screen inside the shell can read: the user, the current site, its manifest and the working language.
export interface ShellValue {
  me: Me;
  site: MeSite;
  manifest: Manifest;
  setSite: (id: number) => void;
  // The working content language (top bar): lists show it, new documents are made in it.
  lang: string;
  setLang: (lang: string) => void;
  // The site's languages; absent while unknown (the default one then).
  locales?: string[];
}

export const ShellContext = createContext<ShellValue | null>(null);

export function useShell(): ShellValue {
  const value = useContext(ShellContext);
  if (!value) throw new Error("useShell needs the Shell");
  return value;
}
