import { useQueries, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useNavigate } from "react-router";
import { ApiError } from "../api/errors";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { useToast } from "../ui";
import { AddTranslationDialog } from "./AddTranslationDialog";
import type { Lang } from "./coverage";
import { Warning } from "./coverage";
import type { Base } from "./editorState";
import { LanguageChips } from "./LanguageChips";
import { OutdatedBanner } from "./OutdatedBanner";
import { SourceChanges } from "./SourceChanges";
import { TranslationsPanel } from "./TranslationsPanel";
import type { Entry } from "./useEntry";
import { entryQuery, useEntryCalls } from "./useEntry";
import type { PanelState } from "./usePanel";

// How far a translation is behind its source: the source moved from v`from` (what the translation matches,
// 0 when it was made from a draft) to v`to`, last published `at`.
export interface Lag {
  locale: string;
  source: string;
  sourceId: string;
  from: number;
  to: number;
  at: string | null;
}

// The lags of the outdated languages of the document, by locale; one appears once its entries are loaded.
// The entry being edited answers from `base`; the others are read from the API.
function useLags(site: number, type: string, entryId: string | undefined, base: Base, languages: Lang[]): Record<string, Lag> {
  const others = languages.filter((l) => l.outdated && l.id !== "" && l.id !== entryId);
  const translations = useQueries({ queries: others.map((l) => entryQuery(site, type, l.id)) });
  const behind: { locale: string; source: string; from: number }[] = [];
  if (base.outdated && entryId !== undefined) behind.push({ locale: base.locale, source: base.sourceLocale, from: base.sourceVersion });
  for (const q of translations) if (q.data) behind.push({ locale: q.data.locale, source: q.data.sourceLocale, from: q.data.sourceVersion });

  const idOf = (locale: string) => languages.find((l) => l.locale === locale)?.id ?? "";
  const sourceIds = [...new Set(behind.map((b) => idOf(b.source)).filter((id) => id !== "" && id !== entryId))];
  const sources = useQueries({ queries: sourceIds.map((id) => entryQuery(site, type, id)) });
  const live = (id: string): Pick<Entry, "publishedVersion" | "lastPublishedAt"> | undefined =>
    id === entryId ? base : sources[sourceIds.indexOf(id)]?.data;

  const out: Record<string, Lag> = {};
  for (const b of behind) {
    const sourceId = idOf(b.source);
    const src = live(sourceId);
    if (src) out[b.locale] = { locale: b.locale, source: b.source, sourceId, from: b.from, to: src.publishedVersion, at: src.lastPublishedAt };
  }
  return out;
}

export interface LanguagesProps {
  type: string;
  // Undefined for a page not created yet: it has no languages.
  entryId?: string;
  title: string;
  base: Base;
  // Unsaved edits on top of the saved draft.
  dirty: boolean;
  canEdit: boolean;
  panel: PanelState;
  // Runs a call that changes the entry, after the pending edits are saved (the editor's `run`).
  act: (call: () => Promise<void>) => Promise<void>;
  version: () => string;
  applied: (changed: Entry) => void;
  // Reads the document's languages again (after an Add that another tab beat).
  refresh: () => Promise<void>;
}

// The document's languages in the editor: the header chips, the Outdated banner, the Translations section, Review
// changes beside the canvas and the Add dialog. Render each part where it goes.
export function useLanguages({ type, entryId, title, base, dirty, canEdit, panel, act, version, applied, refresh }: LanguagesProps) {
  const { site, manifest } = useShell();
  const navigate = useNavigate();
  const toast = useToast();
  const calls = useEntryCalls(site.id, type);
  const client = useQueryClient();
  const [adding, setAdding] = useState<string | null>(null);
  const [review, setReview] = useState<Lag | null>(null);
  const canCreate = manifest.collections[type]?.perms.create ?? false;

  // The entry being edited shows its own state, unsaved edits included.
  const languages = base.languages.map((l) =>
    l.id !== "" && l.id === entryId ? { ...l, status: base.status, changed: base.differs || dirty, outdated: base.outdated } : l,
  );
  const lags = useLags(site.id, type, entryId, base, languages);
  const many = entryId !== undefined && languages.length > 1;
  const open = (l: Lang) => void navigate(`/c/${type}/${l.id}`);
  const add = canCreate ? setAdding : undefined;
  // The languages a limited member may not change (none for an unlimited one): their chips carry a lock.
  const editLocales = manifest.site.editLocales ?? [];
  const locked = editLocales.length > 0 ? languages.map((l) => l.locale).filter((c) => !editLocales.includes(c)) : [];

  const translate = (locale: string, mode: "copy" | "empty") =>
    act(async () => {
      try {
        const created = await calls.translate(entryId!, locale, mode);
        setAdding(null);
        void navigate(`/c/${type}/${created.id}`);
      } catch (err) {
        if (!(err instanceof ApiError && err.status === 422)) throw err;
        const reason = err.problem?.errors?.[0]?.message ?? err.problem?.detail ?? "";
        toast.push({ message: t("lang.add.failed", { locale, reason }), tone: "error" });
        // The language may exist by now (another tab): its chip shows it.
        setAdding(null);
        await refresh();
      }
    });

  const mine = lags[base.locale];
  // Marks against the source version shown (lag.to); when the source went live again meanwhile, its newer version is read.
  const markUpToDate = (lag: Lag) =>
    act(async () => {
      try {
        const marked = await calls.upToDate(entryId!, version(), lag.to);
        applied(marked);
        toast.push({ message: t("lang.marked", { locale: marked.locale, source: marked.sourceLocale, n: marked.sourceVersion }), tone: "success" });
        setReview(null);
      } catch (err) {
        if (!(err instanceof ApiError && err.status === 409 && err.code === "source_changed")) throw err;
        toast.push({ message: t("lang.sourceChanged", { source: lag.source }), tone: "error" });
        await client.invalidateQueries({ queryKey: entryQuery(site.id, type, lag.sourceId).queryKey });
      }
    });

  return {
    chips: many && <LanguageChips languages={languages} current={entryId!} lags={lags} locked={locked} onOpen={open} onAdd={add} />,
    // Beside the status pill: an outdated translation that also has edits shows both.
    badge: entryId !== undefined && base.outdated && <Warning>{t("lang.outdated")}</Warning>,
    banner: base.outdated && mine && <OutdatedBanner lag={mine} live={base.status === "published"} onReview={() => setReview(mine)} onMarkUpToDate={canEdit ? () => void markUpToDate(mine) : undefined} />,
    section: many && (
      <TranslationsPanel
        languages={languages}
        current={entryId!}
        defaultLocale={manifest.site.defaultLocale}
        lags={lags}
        type={type}
        state={panel}
        onReview={setReview}
        onAdd={add}
      />
    ),
    closeReview: () => setReview(null),
    review: review && <SourceChanges type={type} lag={review} onClose={() => setReview(null)} />,
    dialog: adding !== null && (
      <AddTranslationDialog
        locale={adding}
        title={title}
        source={{ locale: base.locale, version: base.status === "published" ? base.publishedVersion : 0 }}
        onClose={() => setAdding(null)}
        onCreate={(mode) => translate(adding, mode)}
      />
    ),
  };
}
