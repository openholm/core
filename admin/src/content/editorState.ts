import type { components } from "../api/schema";
import type { FieldErrors } from "../forms/SchemaForm";
import { changedLine } from "./byline";
import type { Lang } from "./coverage";
import type { Schedule } from "./schedule";
import { scheduleOf } from "./schedule";
import { serverDraft } from "./openEntry";
import type { Entry } from "./useEntry";

// What the editor knows about the saved entry, besides the draft being edited.
export interface Base {
  version: string;
  status: "draft" | "published";
  // Address as last saved.
  slug: string;
  // Address of the published copy, when the server sent it.
  liveSlug?: string;
  // The public address of the saved slug as the server gave it ("/uk/blog/hello"; "" for a type without addresses);
  // undefined for a new entry or an answer without one.
  address?: string;
  publishedVersion: number;
  lastPublishedAt: string | null;
  // Live, and the saved draft differs from the live copy.
  differs: boolean;
  // Schema problems of the saved draft; publishing waits until there are none (the publish checklist).
  issues: Issue[];
  // What the publish checklist suggests without holding publishing back (a block of another theme).
  warnings: Issue[];
  snapshot: string;
  // The draft as the server last answered it (serverDraft): a later answer with the same one changed nothing of it.
  server: string;
  // "Last changed ... by ...", from the entry as the server last answered.
  lastChange: string;
  // The entry's language and the document in every language of the site (empty for a new entry).
  locale: string;
  languages: Lang[];
  // A translation: the language it was made from and the source version it matches; outdated while the
  // source is live with a newer one.
  sourceLocale: string;
  sourceVersion: number;
  outdated: boolean;
  // The pending publish or unpublish and a run that failed; null when there is none.
  schedule: Schedule | null;
}

export type Issue = components["schemas"]["IssueOut"];

// What the editor knows before the first save of a new entry.
export const NEW_STATE = {
  version: "",
  status: "draft" as const,
  slug: "",
  publishedVersion: 0,
  lastPublishedAt: null,
  differs: false,
  issues: [],
  warnings: [],
  lastChange: "",
  locale: "",
  languages: [],
  sourceLocale: "",
  sourceVersion: 0,
  outdated: false,
  schedule: null,
  server: "",
};

// What the server's answer says about publication and the draft's state. `unshared`: unsharedOf the entry.
export function stateOf(e: Entry, meId: number, unshared: string[]) {
  const live = e.live as { slug?: string } | null;
  return {
    version: e.version,
    status: e.status === "published" ? ("published" as const) : ("draft" as const), // an entry is never "missing"
    slug: e.slug,
    liveSlug: live?.slug,
    address: e.address as string | undefined,
    publishedVersion: e.publishedVersion,
    lastPublishedAt: e.lastPublishedAt,
    differs: e.changed,
    issues: e.issues ?? [],
    warnings: e.warnings ?? [],
    lastChange: changedLine(e, meId),
    locale: e.locale,
    languages: e.languages ?? [],
    sourceLocale: e.sourceLocale ?? "",
    sourceVersion: e.sourceVersion ?? 0,
    outdated: e.outdated ?? false,
    schedule: scheduleOf(e),
    server: serverDraft(e, unshared),
  };
}

// The server's schema problems as errors by pointer; the first message of a pointer wins.
export function issueErrors(e: Entry | undefined): FieldErrors {
  const out: FieldErrors = {};
  for (const issue of e?.issues ?? []) if (!(issue.pointer in out)) out[issue.pointer] = issue.message;
  return out;
}

export interface ConflictInfo {
  name?: string;
  at?: string;
}
