import { ApiError } from "../api/errors";
import type { Draft } from "./draft";
import { sharedFields } from "./draft";
import type { Entry } from "./useEntry";

// An entry open for editing against the server's: is its draft still the one the screen started from? A publish, an
// unpublish or a schedule moves the version and leaves the draft, and is no conflict.

// JSON with the keys of every object in order.
function stable(v: unknown): string {
  return JSON.stringify(v, (_, x: unknown) =>
    typeof x === "object" && x !== null && !Array.isArray(x) ? Object.fromEntries(Object.entries(x).sort(([a], [b]) => (a < b ? -1 : 1))) : x,
  );
}

// The draft as the server answered it, to compare with a later answer. `unshared` are left out: they are another
// entry's.
export function serverDraft(e: Pick<Entry, "slug" | "fields" | "blocks">, unshared: string[]): string {
  const fields = Object.entries((e.fields ?? {}) as Record<string, unknown>).filter(([name]) => !unshared.includes(name));
  return stable({ slug: e.slug, fields: Object.fromEntries(fields), blocks: e.blocks ?? [] });
}

// The fields a translation reads from the default language's row and never sends; none for that row itself.
export function unsharedOf(locale: string, defaultLocale: string, schema: unknown): string[] {
  return locale !== "" && locale !== defaultLocale ? sharedFields(schema) : [];
}

// The draft with the shared fields as `fresh` has them; the same draft when they did not change.
export function withSharedOf(d: Draft, fresh: Record<string, unknown>, unshared: string[]): Draft {
  const moved = unshared.filter((name) => stable(d.fields[name]) !== stable(fresh[name]));
  if (moved.length === 0) return d;
  const fields = { ...d.fields };
  for (const name of moved) {
    if (Object.hasOwn(fresh, name)) fields[name] = fresh[name];
    else delete fields[name];
  }
  return { ...d, fields };
}

export const isConflict = (err: unknown) => err instanceof ApiError && err.status === 409 && err.code === "conflict";

interface Fresh {
  // The version the screen has.
  version: () => string;
  read: () => Promise<Entry>;
  // Whether the draft of the entry read is the one the screen has.
  same: (fresh: Entry) => boolean;
  // Takes the version and the state of the entry read.
  take: (fresh: Entry) => void;
}

// Runs a call that needs the entry's version. On a conflict it looks before it tells: when only the version moved, it is
// taken and the call runs once more (with the entry read); else the conflict stands.
export async function onFreshVersion<T>(call: (version: string, fresh?: Entry) => Promise<T>, { version, read, same, take }: Fresh): Promise<T> {
  try {
    return await call(version());
  } catch (err) {
    if (!isConflict(err)) throw err;
    const fresh = await read().catch(() => null);
    if (!fresh || !same(fresh)) throw err;
    take(fresh);
    return call(version(), fresh);
  }
}
