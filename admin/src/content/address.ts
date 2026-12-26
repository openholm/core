import type { Manifest } from "../shell/context";

type Collection = Manifest["collections"][string];

// The home page's fixed slug (pages' fixedSlugs): its address is the language root, its <title> the site name.
export const isHome = (slug: string) => slug === "home";

// The collection holds the site's home page: "home" is one of its fixed slugs (pages; not a blog post named home).
export const hasHome = (collection: Pick<Collection, "fixedSlugs">): boolean => collection.fixedSlugs.some(isHome);

// How a site writes the language in addresses (site.url_mode): "unprefixed" leaves it out for the default language,
// "prefixed" puts it in front of every address.
export type UrlMode = "unprefixed" | "prefixed";

// The address prefix of a language as the public site uses it: "/<locale>" for every language on a prefixed site;
// else none for the site's default language and "/<locale>" for another (site.PublicURL).
export const prefixOf = (locale: string, defaultLocale: string, urlMode: UrlMode = "unprefixed") =>
  locale === "" || (locale === defaultLocale && urlMode !== "prefixed") ? "" : `/${locale}`;

// The old guess at an address, "/" for the home page and "/<slug>" for the rest, behind the language prefix: for an
// entry the server sent no address for (an answer from before entries carried one).
export function addressOf(slug: string, prefix = ""): string {
  return isHome(slug) ? `${prefix}/` : `${prefix}/${slug}`;
}

// What an address starts with before the entry's slug: "/uk/blog/" for "/uk/blog/hello" with slug "hello"; null
// when the address does not end in the slug (the home page's "/").
export function headOf(address: string, slug: string): string | null {
  return slug !== "" && address.endsWith(`/${slug}`) ? address.slice(0, address.length - slug.length) : null;
}

// Where a document's address comes from in the editor and the lists: the server's.
export interface AddressSource {
  // The entry's address as the server gave it (entry.address) for its saved slug; undefined for a new entry, or an
  // answer without one.
  address?: string | undefined;
  // The slug that address is for.
  savedSlug: string;
  // The entry's language and the site's default one (the language prefix).
  locale: string;
  defaultLocale: string;
  // How the site writes the language in addresses (manifest site.urlMode); unprefixed when absent.
  urlMode?: UrlMode | undefined;
  // The collection's addressBase: where a new entry's address starts ("/blog/"); "" when its entries have none,
  // undefined in a manifest from before it was sent.
  base?: string | undefined;
  // The collection holds the home page (hasHome): the slug "home" is the language root.
  home?: boolean | undefined;
}

// The part of the address before the slug, for the URL field: the server's address without its saved slug, else the
// type's base behind the language prefix; null when the entries have no address.
export function addressHead(src: AddressSource): string | null {
  if (src.address !== undefined) {
    if (src.address === "") return null;
    return headOf(src.address, src.savedSlug) ?? `${prefixOf(src.locale, src.defaultLocale, src.urlMode)}/`;
  }
  if (src.base === "") return null;
  return `${prefixOf(src.locale, src.defaultLocale, src.urlMode)}${src.base ?? "/"}`;
}

// The address of the entry with slug: the server's with the saved slug swapped for slug (the home page's stays as it
// is, and typing "home" gives the language root), else the type's base and slug; null when the entries have no address.
export function addressWith(src: AddressSource, slug: string): string | null {
  if (src.address !== undefined && src.address !== "" && headOf(src.address, src.savedSlug) === null) return src.address;
  if (src.address === undefined && src.base === undefined) return addressOf(slug, prefixOf(src.locale, src.defaultLocale, src.urlMode));
  const head = addressHead(src);
  if (head !== null && src.home && isHome(slug)) return `${prefixOf(src.locale, src.defaultLocale, src.urlMode)}/`;
  return head === null ? null : head + slug;
}

// The address a list row shows: the server's, else the old guess (an answer without one); "" for none.
export function rowAddress(e: { address?: string; slug: string }): string {
  return e.address ?? addressOf(e.slug);
}

// The collection's addressBase as the manifest sends it (undefined in one from before it did).
export const baseOf = (collection: Collection): string | undefined => (collection as { addressBase?: string }).addressBase;
