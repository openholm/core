// Whether the person may make a document of this type here. It starts in the site's default language, so a role that
// edits other languages only cannot.
export function mayCreate(collection: { perms: { create: boolean } }, site: { defaultLocale: string; editLocales?: string[] | null }): boolean {
  const only = site.editLocales ?? [];
  return collection.perms.create && (only.length === 0 || only.includes(site.defaultLocale));
}
