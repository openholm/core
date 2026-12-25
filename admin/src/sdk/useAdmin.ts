import { useShell } from "../shell/context";

export interface AdminContext {
  site: { id: number; name: string; locales: string[]; timeZone: string };
  me: { id: number; name: string };
  // The working content language (the admin itself is English only).
  lang: string;
  // Whether the person holds perm on the site: a hint for the screen, the server decides.
  can(perm: string): boolean;
}

// The site, the person and the working language of the admin around an extension.
export function useAdmin(): AdminContext {
  const { me, site, manifest, lang, locales } = useShell();
  const perms = manifest.permissions;
  return {
    site: {
      id: site.id,
      name: site.name,
      locales: locales ?? [manifest.site.defaultLocale],
      timeZone: manifest.site.timeZone ?? "UTC",
    },
    me: { id: me.id, name: me.name },
    lang: lang ?? manifest.site.defaultLocale,
    can: (perm) => perms.includes(perm),
  };
}
