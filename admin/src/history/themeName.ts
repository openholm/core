import { useShell } from "../shell/context";

// The name of a theme for people: the manifest's for a theme the site is prepared for, else its id.
export function useThemeName(): (id: string) => string {
  const { manifest } = useShell();
  return (id) => manifest.site.themes.find((th) => th.id === id)?.name ?? id;
}
