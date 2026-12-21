import { ApiError } from "../api/errors";
import { t } from "../i18n/t";
import type { Entry } from "./useEntry";

// kept: the language was left alone because another one failed first (the source of an Unpublish all).
export type LangOutcome = { locale: string; ok: true } | { locale: string; ok: false; reason: string; kept?: true };

type Lang = NonNullable<Entry["languages"]>[number];

// A language the publish pass has something to do for: a draft, or a live copy with a newer draft.
const publishable = (l: Lang) => l.status === "draft" || (l.status === "published" && l.changed);
const live = (l: Lang) => l.status === "published";

const countOf = (e: Entry, pick: (l: Lang) => boolean) => (e.languages ?? []).filter(pick).length;

// "Publish all" shows for a document with more than one existing language when at least one has something to do
// (e.g. en live and uk a draft: only "Publish all" reaches uk). "Unpublish all" shows when more than one is live.
const existing = (l: Lang) => l.status !== "missing";
export const canPublishAll = (e: Entry) => countOf(e, existing) > 1 && countOf(e, publishable) > 0;
export const canUnpublishAll = (e: Entry) => countOf(e, live) > 1;

const reasonOf = (err: unknown) => (err instanceof ApiError && err.problem?.detail ? err.problem.detail : t("list.failed"));

// Runs one write per language in order, never stopping at a failure. The languages are loaded first, since only
// the entry says which one is the source (sourceLocale "") and carries the version the write needs. A write can
// move the other entries' versions, so after the first one each language is read again just before its turn.
async function runAll(
  e: Entry,
  pick: (l: Lang) => boolean,
  order: (loaded: Entry[]) => Entry[],
  load: (id: string) => Promise<Entry>,
  write: (id: string, version: string) => Promise<Entry>,
  keep?: (target: Entry, outcomes: LangOutcome[]) => boolean,
): Promise<LangOutcome[]> {
  const outcomes: LangOutcome[] = [];
  const loaded = new Map<string, Entry>();
  const langs = (e.languages ?? []).filter((l) => l.id !== "" && pick(l));
  for (const l of langs) {
    try {
      loaded.set(l.locale, await load(l.id));
    } catch (err) {
      outcomes.push({ locale: l.locale, ok: false, reason: reasonOf(err) });
    }
  }
  let written = false;
  for (const target of order(langs.filter((l) => loaded.has(l.locale)).map((l) => loaded.get(l.locale)!))) {
    const locale = target.locale;
    if (keep?.(target, outcomes)) {
      outcomes.push({ locale, ok: false, reason: "", kept: true });
      continue;
    }
    try {
      const entry = written ? await load(target.id) : target;
      written = true;
      await write(entry.id, entry.version);
      outcomes.push({ locale, ok: true });
    } catch (err) {
      outcomes.push({ locale, ok: false, reason: reasonOf(err) });
    }
  }
  return outcomes;
}

// The source first (a translation is checked against its source), then the others in the site's order.
const sourceFirst = (loaded: Entry[]) => [...loaded.filter((x) => x.sourceLocale === ""), ...loaded.filter((x) => x.sourceLocale !== "")];

export function publishAll(e: Entry, load: (id: string) => Promise<Entry>, publish: (id: string, version: string) => Promise<Entry>): Promise<LangOutcome[]> {
  return runAll(e, publishable, sourceFirst, load, publish);
}

// The reverse: translations first, the source last. The source stays live when a translation failed, so no
// translation is left live without its source.
export function unpublishAll(e: Entry, load: (id: string) => Promise<Entry>, unpublish: (id: string, version: string) => Promise<Entry>): Promise<LangOutcome[]> {
  const keepSource = (target: Entry, outcomes: LangOutcome[]) => target.sourceLocale === "" && outcomes.some((o) => !o.ok);
  return runAll(e, live, (loaded) => sourceFirst(loaded).reverse(), load, unpublish, keepSource);
}

// One toast for the run: success when every language went through; otherwise an error toast with the
// successes (if any) and then the failures with their reasons.
export function outcomeToast(outcomes: LangOutcome[], kind: "publish" | "unpublish"): { message: string; tone: "success" | "error" } {
  const done = outcomes.filter((o) => o.ok).map((o) => o.locale);
  const bad = outcomes.filter((o): o is Extract<LangOutcome, { ok: false }> => !o.ok);
  const failed = bad.filter((o) => !o.kept).map((o) => `${o.locale} (${o.reason})`);
  const kept = bad.filter((o) => o.kept).map((o) => t("list.sourceKept", { locale: o.locale }));
  const okKey = kind === "publish" ? "list.publishedAll" : "list.unpublishedAll";
  const failKey = kind === "publish" ? "list.notPublished" : "list.notUnpublished";
  const okText = done.length > 0 ? t(okKey, { locales: done.join(", ") }) : "";
  if (bad.length === 0) return { message: okText, tone: "success" };
  let failText = failed.length > 0 ? t(failKey, { items: failed.join(", ") }) : "";
  if (kept.length > 0) failText = failText ? `${failText}; ${kept.join(", ")}` : kept.join(", ");
  if (okText) return { message: `${okText}; ${failText}`, tone: "error" };
  return { message: failText.charAt(0).toUpperCase() + failText.slice(1), tone: "error" };
}
