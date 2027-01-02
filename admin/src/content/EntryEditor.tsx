import { useQueryClient } from "@tanstack/react-query";
import { Plus, Undo2 } from "lucide-react";
import type { ReactNode } from "react";
import { useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useParams } from "react-router";
import { ApiError } from "../api/errors";
import type { FieldErrors, Schema } from "../forms/SchemaForm";
import { t } from "../i18n/t";
import { PreviewFrame } from "../preview/PreviewFrame";
import { ShareDialog, useOpenInTab } from "../preview/ShareDialog";
import { Stage, usePreviewMode } from "../preview/Stage";
import { useBlockActions } from "../preview/useBlockActions";
import { NotFound } from "../shell/Placeholders";
import { useShell } from "../shell/context";
import { useLeaveGuard } from "../shell/useLeaveGuard";
import { useTabUnsaved } from "../shell/tabs/unsaved";
import { validZone } from "../forms/datetime";
import { tokens } from "../forms/pointer";
import { altSignature } from "../media/altSignature";
import { refreshLibrary } from "../media/libraryApi";
import { useMediaDrawer } from "../media/MediaDrawer";
import { MediaScopeContext } from "../media/scope";
import { PhotoLandingContext, usePhotoLanding } from "../media/landing";
import { useVocabularyTree, vocabOf } from "../taxonomy/api";
import { TermParentPanel } from "../taxonomy/TermParentPanel";
import { Button, IconButton, InlineAlert, Skeleton, useConfirm, useToast } from "../ui";
import { hasForm } from "./canvas/BlockNode";
import { Canvas } from "./canvas/Canvas";
import { docToBlocks, isTextBlock } from "./canvas/convert";
import type { CanvasHandle, TextState } from "./canvas/Canvas";
import { dropStalePlaceholders } from "./canvas/pendingUploads";
import { useMovedToTrash } from "../trash/api";
import { DeleteEntryDialog, existingLanguages, liftText, needsConfirm, trashesLive } from "./DeleteEntryDialog";
import { DocHead } from "./DocHead";
import { coverField, coverPid, DocPanel, DocRail } from "./DocPanel";
import type { BlockDef, Draft, PatternDef, StarterDef, UnavailableDef, UnsupportedDef } from "./draft";
import { adoptIds, blockId, clearedThemes, blockIndexOf, blockType, docFields, isObject, labelOfBlock, payloadOf, pruneErrors, seedDraft, slugify, snapshotOf, unshownPointers, validateDraft, withoutShared } from "./draft";
import { EditorHeader } from "./EditorHeader";
import type { EditorHeaderProps } from "./EditorHeader";
import type { Pick, Place } from "./canvas/insert";
import { patternRowsOf, slashItems } from "./canvas/SlashMenu";
import { starterNodes } from "./canvas/Starters";
import { AddBlock } from "./phone/AddBlock";
import { BlockDock } from "./phone/BlockDock";
import { focusAfterInsert } from "./phone/focusAfterInsert";
import { NewDocument } from "./phone/NewDocument";
import { blockRows } from "./phone/blockRows";
import { BlocksScreen } from "./phone/BlocksScreen";
import { FormatButtons } from "./phone/FormatButtons";
import { LayerScreen } from "./phone/LayerScreen";
import phoneStyles from "./phone/phone.module.css";
import { PhoneBack, PhoneHeader } from "./phone/PhoneHeader";
import { useLayer } from "./phone/useLayer";
import { usePhone } from "../ui/usePhone";
import { mayCreate } from "./mayCreate";
import type { CanvasGlobals } from "./globals";
import type { DocUse } from "./globals";
import { GLOBAL_TYPE, useCreateGlobal, useGlobalUses, useGlobals } from "./globals";
import { InUseDialog, inUsePages, pageCount, UsedOnPanel } from "./UsedOn";
import styles from "./EntryEditor.module.css";
import type { Base } from "./editorState";
import { issueErrors, NEW_STATE, stateOf } from "./editorState";
import { addressHead, addressWith, baseOf, hasHome, isHome } from "./address";
import { fieldAt, jumpTo } from "./jump";
import { MenuPanel } from "./MenuPanel";
import { SaveIndicator } from "./SaveIndicator";
import { inMore, inSeo, SeoPanel } from "./SeoPanel";
import { UnshownErrors, whereOf } from "./UnshownErrors";
import { useAutosave } from "./useAutosave";
import { onFreshVersion, serverDraft, unsharedOf, withSharedOf } from "./openEntry";
import { useConflict } from "./useConflict";
import { useOutside } from "./useOutside";
import { useLanguages } from "./useLanguages";
import { usePanel } from "./usePanel";
import { itemVars, labelText, listPathOf, pluralText } from "./labels";
import { rememberRecent } from "../shell/palette/recent";
import type { Entry } from "./useEntry";
import { pillOf, useEntry, useEntryCalls } from "./useEntry";
import { scheduleLabel, skippedText, timeErrorsOf } from "./schedule";
import { ScheduleFailed, ScheduledNote } from "./ScheduleNotes";
import type { ScheduleSubmit } from "./ScheduleSheet";
import { ScheduleSheet } from "./ScheduleSheet";

// A document that is not there (yet) on a phone: the frame's bars are hidden, so it brings its own way back.
function Bare({ type, children }: { type: string; children: ReactNode }) {
  const phone = usePhone();
  const { manifest } = useShell();
  const collection = manifest.collections[type];
  if (!phone) return children;
  return (
    <>
      <div className={styles.bare}>
        <PhoneBack to={collection ? listPathOf(type, collection) : "/"} />
      </div>
      {children}
    </>
  );
}

// Screen of /c/:type/:id and /c/:type/new.
export function EntryEditor() {
  const { type, id } = useParams();
  const { manifest } = useShell();
  const collection = type ? manifest.collections[type] : undefined;
  if (!type || !collection) {
    return (
      <Bare type={type ?? ""}>
        <NotFound />
      </Bare>
    );
  }
  return id === undefined ? <NewEntry type={type} /> : <ExistingEntry type={type} id={id} />;
}

function NewEntry({ type }: { type: string }) {
  const { manifest } = useShell();
  const collection = manifest.collections[type];
  if (!collection || !mayCreate(collection, manifest.site)) {
    return (
      <Bare type={type}>
        <InlineAlert tone="error">{t("editor.noCreate")}</InlineAlert>
      </Bare>
    );
  }
  return <EditorBody type={type} />;
}

function Loading() {
  return (
    <div role="status" aria-label={t("ui.loading")} className={styles.loading}>
      <Skeleton height={28} width="30%" />
      <Skeleton height={36} />
      <Skeleton height={120} />
    </div>
  );
}

function ExistingEntry({ type, id }: { type: string; id: string }) {
  const { me, site, manifest } = useShell();
  const toast = useToast();
  const query = useEntry(site.id, type, id);
  // Bumped after a reload so the editor starts again from the fresh entry.
  const [generation, setGeneration] = useState(0);
  // The theme looked at in the preview of a theme test: kept while the editor is open, also over a reload.
  const [theme, setTheme] = useState<string | null>(null);
  // The palette lists the documents opened lately (empty query).
  const loadedTitle = query.data ? query.data.title || t("list.untitled") : undefined;
  const collection = manifest.collections[type];
  useEffect(() => {
    if (loadedTitle === undefined || !collection) return;
    rememberRecent(me.id, site.id, { kind: "doc", label: loadedTitle, route: `/c/${type}/${id}`, sub: pluralText(collection) });
  }, [me.id, site.id, type, id, loadedTitle, collection]);

  if (query.isError && !query.data) {
    const missing = query.error instanceof ApiError && query.error.status === 404;
    return (
      <Bare type={type}>
        {missing ? (
          <NotFound />
        ) : (
          <InlineAlert tone="error" action={<Button size="sm" onClick={() => void query.refetch()}>{t("common.retry")}</Button>}>
            {t("shell.loadFailed")}
          </InlineAlert>
        )}
      </Bare>
    );
  }
  // Cached data from an earlier visit may be stale; an editor must start from what the server has now.
  if (!query.data || !query.isFetchedAfterMount) {
    return (
      <Bare type={type}>
        <Loading />
      </Bare>
    );
  }

  // The entry as the server has it now, or null when the fetch failed.
  async function latest(): Promise<Entry | null> {
    const result = await query.refetch();
    if (result.isSuccess) return result.data;
    toast.push({ message: t("editor.reloadFailed"), tone: "error" });
    return null;
  }
  async function reload() {
    if (await latest()) setGeneration((g) => g + 1);
  }
  // A choice that left the test counts for nothing.
  const previewTheme = manifest.site.themes.some((th) => th.id === theme) ? theme : null;
  return (
    <EditorBody
      key={`${id}:${generation}`}
      type={type}
      entry={query.data}
      reload={reload}
      latest={latest}
      previewTheme={previewTheme}
      onPreviewTheme={setTheme}
    />
  );
}

const freshFields = (e: Entry) => (isObject(e.fields) ? e.fields : {});

// A save that was not sent: the draft has problems, which are shown at their fields.
class InvalidDraft extends Error {}

// The draft is to blame, not the connection or the server.
const isRefusal = (err: unknown) => err instanceof InvalidDraft || (err instanceof ApiError && err.status === 422);

type Busy = "publish" | "unpublish" | "schedule" | "discard" | "delete" | "languages" | "ready" | null;

interface EditorBodyProps {
  type: string;
  // Missing for a page not created yet.
  entry?: Entry;
  // Refetches the entry and starts the editor again from it.
  reload?: () => Promise<void>;
  // Refetches the entry without touching what is being edited.
  latest?: () => Promise<Entry | null>;
  // Of the preview in a theme test; missing for a new page, which has no preview.
  previewTheme?: string | null;
  onPreviewTheme?: (theme: string) => void;
}

// A manifest without unavailable block types (one from before M6, a test fixture).
const NO_BLOCKS: Record<string, UnavailableDef> = {};
const NO_UNSUPPORTED: Record<string, UnsupportedDef> = {};
const NO_STARTERS: StarterDef[] = [];
const NO_PATTERNS: PatternDef[] = [];

function EditorBody({ type, entry, reload, latest, previewTheme = null, onPreviewTheme }: EditorBodyProps) {
  const { me, site, manifest, lang } = useShell();
  const collection = manifest.collections[type]!;
  const { perms } = collection;
  const defs = collection.blocks as Record<string, BlockDef>;
  const unavailable = (collection.unavailableBlocks ?? NO_BLOCKS) as Record<string, UnavailableDef>;
  const unsupported = (collection.unsupportedBlocks ?? NO_UNSUPPORTED) as Record<string, UnsupportedDef>;
  // Labels of the locked block types (another theme's, or not rendered by this theme) for the error lists.
  const locked = useMemo(() => ({ ...unavailable, ...unsupported }), [unavailable, unsupported]);
  const starters = (collection.starters ?? NO_STARTERS) as StarterDef[];
  const patterns = (collection.patterns ?? NO_PATTERNS) as PatternDef[];
  // A type without a draft preview (manifest preview false) has no Split, Preview or preview link; one without blocks
  // (hasBlocks false: terms, authors) no block canvas, and its saves send no blocks. A manifest from before these
  // flags has both.
  const hasPreview = (collection as { preview?: boolean }).preview !== false;
  const hasBlocks = (collection as { hasBlocks?: boolean }).hasBlocks !== false;
  const navigate = useNavigate();
  const toast = useToast();
  const calls = useEntryCalls(site.id, type);
  const moved = useMovedToTrash(site.id);
  const client = useQueryClient();
  const confirm = useConfirm();
  const isNew = entry === undefined;
  // A translation never sends its shared fields: they belong to the default language's row, and the panel shows them
  // locked with a link to that row.
  const defaultLocale = manifest.site.defaultLocale;
  const entryLocale = entry?.locale ?? "";
  const unshared = useMemo(() => unsharedOf(entryLocale, defaultLocale, collection.fields), [entryLocale, defaultLocale, collection.fields]);

  // The page as saved, and the page the editor starts from: without the empty image blocks of an upload that never
  // ended (the editor was left mid-upload), which the next autosave then removes from the saved page.
  const [seeded] = useState(() => {
    const saved = seedDraft(entry, defs);
    const blocks = dropStalePlaceholders(saved.blocks);
    return { saved, initial: blocks === saved.blocks ? saved : { ...saved, blocks } };
  });
  const initial = seeded.initial;
  const [draft, setDraft] = useState<Draft>(initial);
  const draftRef = useRef(draft);
  const canvas = useRef<CanvasHandle>(null);
  const [base, setBase] = useState<Base>(() => ({
    ...(entry ? stateOf(entry, me.id, unshared) : NEW_STATE),
    snapshot: snapshotOf(seeded.saved),
  }));
  // The saves read the newest base, not the one their render saw.
  const baseRef = useRef(base);
  const commit = (next: Base) => {
    baseRef.current = next;
    setBase(next);
  };
  // A new page takes its address from the title until the author types one.
  const slugTouched = useRef(!isNew);
  const [serverErrors, setServerErrors] = useState<FieldErrors>(() => issueErrors(entry));
  const [clientErrors, setClientErrors] = useState<FieldErrors>({});
  const [attempted, setAttempted] = useState(false);
  const [busy, setBusy] = useState<Busy>(null);
  // Timestamp (ms) until which "Ready to publish" stays disabled after a send or 429; 0 when ready to click.
  const [readyUntil, setReadyUntil] = useState(0);
  const readyLocked = readyUntil > 0;
  useEffect(() => {
    if (readyUntil === 0) return;
    const ms = Math.max(0, readyUntil - Date.now());
    const timer = setTimeout(() => setReadyUntil(0), ms);
    return () => clearTimeout(timer);
  }, [readyUntil]);
  const conflicts = useConflict(reload, latest, (fresh) => {
    // My draft stays; the version, the state and the saved draft to compare with are theirs, so the save
    // sends mine whenever it differs from what the server has now.
    commit({ ...stateOf(fresh, me.id, unshared), slug: baseRef.current.slug, snapshot: snapshotOf(seedDraft(fresh, defs)) });
    autosave.resume();
    void autosave.flush();
  });
  const [scrollTick, setScrollTick] = useState(0);
  // Raised by a jump to a field under More of the SEO section.
  const [moreAsk, setMoreAsk] = useState(0);
  const [sharing, setSharing] = useState(false);
  // The delete dialog of a document in more than one language.
  const [askDelete, setAskDelete] = useState(false);
  // The Schedule sheet, and the Publish menu's note popover (opened by the failed banner's Review and publish…).
  const [scheduling, setScheduling] = useState(false);
  const [noting, setNoting] = useState(false);
  // On a phone the page details and the preview are screens over the text.
  const phone = usePhone();
  const layers = useLayer();
  const layer = layers.layer;
  const view = usePreviewMode(canvas, phone ? { shown: layer?.kind === "preview", open: () => layers.open({ kind: "preview" }), close: () => layers.close() } : undefined);
  const panel = usePanel(phone ? "edit" : view.mode);
  // The open block's screen: its form is drawn into this element by the card in the text.
  const [blockHost, setBlockHost] = useState<HTMLElement | null>(null);
  const [text, setText] = useState<TextState | null>(null);
  const [undoable, setUndoable] = useState(false);
  // A new document on a phone: the starter picked for it. Its blocks go only into the request that creates it.
  const [starter, setStarter] = useState<string | null>(null);
  // The toasts that offer to bring a deleted block back: they go with the editor.
  const deleted = useRef<number[]>([]);
  const dismissToast = useRef(toast.dismiss);
  dismissToast.current = toast.dismiss;
  useEffect(() => () => deleted.current.forEach((id) => dismissToast.current(id)), []);
  // How far the Blocks screen is scrolled: Back from Add block returns to the same rows.
  const blocksScroll = useRef(0);
  const openBlock = layer?.kind === "block" && draft.blocks.some((b) => blockId(b) === layer.id) ? layer : null;
  const canvasPhone = phone
    ? {
        openBlock: openBlock?.id ?? null,
        field: openBlock?.field,
        onOpen: (id: string, field?: string) => layers.open({ kind: "block", id, ...(field !== undefined ? { field } : {}) }),
        host: blockHost,
        onText: setText,
        onUndoable: setUndoable,
      }
    : undefined;
  function openChecklist() {
    panel.show("checklist");
    if (phone && layer?.kind !== "details") layers.open({ kind: "details" });
  }
  // Adds what was picked on the Add block screen, then leaves the screens: a text block takes the caret, a card opens
  // its fields, anything else is shown.
  function addPicked(pick: Pick, place: Place) {
    const made = canvas.current?.insert(pick, place);
    if (!made) return layers.closeAll();
    if (made.kind === "text") return focusAfterInsert(layers.closeAll, () => canvas.current?.focusBlock(made.index));
    layers.closeAll(() => (made.kind === "form" ? layers.open({ kind: "block", id: made.id }) : canvas.current?.show(made.index)));
  }
  // Deletes a block from the Blocks screen: nothing is asked, the toast brings it back.
  function deleteFromList(index: number, name: string) {
    const removed = canvas.current?.take(index);
    if (!removed) return;
    const id: number = toast.push({
      message: t("editor.phone.deleted", { block: name }),
      timeout: 8000,
      action: {
        label: t("editor.undo"),
        onClick: () => {
          canvas.current?.putBack(removed);
          toast.dismiss(id);
        },
      },
    });
    deleted.current.push(id);
  }
  // A term of a vocabulary: its list is /t/:type; in a tree, the panel shows its Parent and a delete tells where its
  // children go.
  const taxonomy = collection.kind === "taxonomy";
  const listPath = listPathOf(type, collection);
  const termTree = useVocabularyTree(site.id, vocabOf(type), entry?.locale ?? "", "", taxonomy && !isNew);
  // The site's global blocks, when this type can place one: the Patterns tab, reference cards, Save as global block
  // (on the default language only: a new global block starts there).
  const placesGlobals = useMemo(() => Object.values(defs).some((d) => d.kind === "global"), [defs]);
  // A global block itself: its pages are counted for the publish and unpublish questions; a refused trash lists them.
  const isGlobal = collection.kind === "global";
  const globalUses = useGlobalUses(site.id, entry?.docId ?? "", isGlobal && entry !== undefined);
  const shownOn = globalUses.data ? pageCount(globalUses.data) : 0;
  const [inUse, setInUse] = useState<DocUse[] | null>(null);
  const pageLocale = entry?.locale || manifest.site.defaultLocale;
  const globalsList = useGlobals(site.id, pageLocale, placesGlobals);
  const createGlobal = useCreateGlobal(site.id);
  const globalColl = manifest.collections[GLOBAL_TYPE];
  const mayCreateGlobal = !!globalColl?.perms.create && !!globalColl?.perms.publish && pageLocale === manifest.site.defaultLocale;
  const mayEditGlobals = !!globalColl && (globalColl.perms.edit || globalColl.perms.editOwn);
  const canvasGlobals = useMemo<CanvasGlobals | undefined>(() => {
    if (!placesGlobals) return undefined;
    const list = globalsList.data ?? [];
    return {
      list,
      byDoc: globalsList.data ? new Map(list.map((g) => [g.doc, g])) : undefined,
      save: mayCreateGlobal ? async (title, blocks) => (await createGlobal.mutateAsync({ title, blocks })).doc : undefined,
      edit: mayEditGlobals ? (g) => navigate(`/c/${GLOBAL_TYPE}/${g.id}`) : undefined,
    };
  }, [placesGlobals, globalsList.data, mayCreateGlobal, mayEditGlobals, createGlobal, navigate]);
  const treeTerm = taxonomy && entry !== undefined && termTree.data?.vocabulary.tree === true;
  const subterms = treeTerm ? (termTree.data?.terms.find((x) => x.doc === entry?.docId)?.children ?? 0) : 0;
  const panelRef = useRef(panel);
  panelRef.current = panel;
  const onBlockAction = useBlockActions(canvas, view.inCanvas, confirm);
  const openInTab = useOpenInTab(type, entry?.id ?? "", previewTheme);
  const root = useRef<HTMLDivElement>(null);
  const listed = useRef<HTMLDivElement>(null);
  // The publish, unpublish or discard in flight: a save waits for it, then reads the version it returned.
  const operation = useRef<Promise<unknown> | null>(null);
  // A new page once its POST answered: later saves go to it (one page per editor), `sent` the last draft it holds.
  const created = useRef<{ id: string; version: string; sent: Draft } | null>(null);

  const dirty = snapshotOf(draft) !== base.snapshot;
  const autosave = useAutosave({
    save: persist,
    auto: !isNew,
    hasWork: () => mayWrite() && (isNew || snapshotOf(draftRef.current) !== baseRef.current.snapshot),
  });
  // A stale upload placeholder left out of the start draft is a change to save, though nothing was typed.
  useEffect(() => {
    if (!isNew && snapshotOf(initial) !== base.snapshot) autosave.touch();
    // Once, on opening the page.
  }, []);
  // A new page is not saved by itself, so its edits count from the first keystroke. A save that is only waiting
  // goes out on leaving instead of asking.
  const waiting = !isNew && (autosave.state === "pending" || autosave.state === "saving");
  // What a publish, a save or a move to the trash elsewhere does to this screen.
  const outside = useOutside({
    entry,
    read: calls.read,
    version: () => baseRef.current.version,
    same: sameDraft,
    take,
    edited: () => canEdit && snapshotOf(draftRef.current) !== baseRef.current.snapshot,
    autosave,
    conflicts,
    reload,
  });
  // A page in the trash saves nothing more: only what was typed is worth asking about.
  const unsaved = isNew || outside.gone ? dirty : autosave.unsaved;
  const guard = useLeaveGuard(unsaved, () => (waiting ? saveAll() : null));
  // The document's tab shows ● while this work is not saved (or its save failed).
  useTabUnsaved(unsaved);
  const errors: FieldErrors = { ...clientErrors, ...serverErrors };
  // Every error no field shows (text blocks, locked blocks, properties no form renders) is listed above the canvas.
  const unshown = unshownPointers(errors, draft, collection.fields, defs);

  const slugFixed = !isNew && collection.fixedSlugs.includes(base.slug);
  const homeType = hasHome(collection);
  const live = base.status === "published";
  // A member limited to some languages reads the others but never changes them (no fields, no autosave).
  const editLocales = manifest.site.editLocales ?? [];
  const outOfScope = !isNew && editLocales.length > 0 && base.locale !== "" && !editLocales.includes(base.locale);
  const canEdit = !outOfScope && (isNew ? perms.create : perms.edit || (perms.editOwn && entry.createdBy === me.id));
  const readOnly = !canEdit || outside.gone;
  function mayWrite(): boolean {
    return canEdit && !outside.isGone();
  }
  const translation = !isNew && entryLocale !== "" && entryLocale !== defaultLocale;
  // A new document starts in the site's default language, whatever the working language is: the content module takes no
  // other; the rest are added to it as translations.
  const createLocale = isNew ? defaultLocale : lang;
  const defaultRow = base.languages.find((l) => l.locale === defaultLocale && l.id !== "");
  const shared = unshared.length > 0 ? { locale: defaultLocale, href: defaultRow ? `/c/${type}/${defaultRow.id}` : undefined } : undefined;
  const drawer = useMediaDrawer((files) => canvas.current?.insertMedia(files), !readOnly);

  // Only the address blocks an existing page's save: anything else the server stores and reports as issues. A new page
  // needs all of it on a desktop, and on a phone its title too.
  const titlePointer = `/fields/${collection.titleField}`;
  const blocking = (found: FieldErrors): FieldErrors => {
    if (isNew && !phone) return found;
    if (isNew) {
      const title = draftRef.current.fields[collection.titleField];
      const empty = typeof title !== "string" || title.trim() === "";
      const kept = Object.entries(found).filter(([pointer]) => pointer === "/slug" || pointer === titlePointer);
      return { ...(empty ? { [titlePointer]: t("forms.error.required") } : {}), ...Object.fromEntries(kept) };
    }
    const slug = found["/slug"];
    return slug === undefined ? {} : { "/slug": slug };
  };

  // ---- Edits ----
  function edit(change: (d: Draft) => Draft) {
    const before = draftRef.current;
    const next = change(before);
    draftRef.current = next;
    setDraft(next);
    // Errors follow their block when blocks move; an edit drops only the errors of what it changed.
    setServerErrors((e) => pruneErrors(e, before, next));
    if (attempted) setClientErrors(blocking(validateDraft(next, collection.fields, defs, slugFixed, homeType)));
    // Taking the server's block ids is not an edit.
    if (!isNew && snapshotOf(next) !== baseRef.current.snapshot && !outside.editedOver()) autosave.touch();
  }

  function setFields(value: unknown) {
    const fields = isObject(value) ? value : {};
    edit((d) => {
      const title = fields[collection.titleField];
      const slug = slugTouched.current ? d.slug : slugify(typeof title === "string" ? title : "");
      return { ...d, fields, slug };
    });
  }

  function setSlug(slug: string) {
    slugTouched.current = true;
    edit((d) => ({ ...d, slug }));
  }

  const setBlocks = (blocks: unknown[]) => edit((d) => ({ ...d, blocks }));

  // ---- Saving ----
  // Shows what an API failure means on screen. `quiet` leaves the generic toast to the save indicator.
  function fail(err: unknown, quiet = false) {
    if (err instanceof ApiError) {
      if (err.status === 409 && err.code === "conflict" && !isNew) {
        outside.conflict({ name: err.problem?.updatedByName, at: err.problem?.updatedAt });
        return;
      }
      if (err.status === 422) {
        const found: FieldErrors = {};
        for (const e of err.problem?.errors ?? []) {
          if (e.location && !(e.location in found)) found[e.location] = e.message ?? t("forms.error.invalid");
        }
        // The format is checked before sending, so a refusal of "home" means the language has its home page.
        if ("/slug" in found && homeType && !slugFixed && isHome(draftRef.current.slug)) found["/slug"] = t("doc.address.homeTaken");
        if (Object.keys(found).length > 0) {
          setServerErrors(found);
          if (isNew) showErrors(found);
          else if (phone && !quiet) {
            // The checklist is what tells about them on a phone.
            commit({ ...baseRef.current, issues: Object.entries(found).map(([pointer, message]) => ({ pointer, message })) });
            openChecklist();
          }
          return;
        }
      }
      if (err.status === 403) {
        toast.push({ message: t("editor.forbidden"), tone: "error" });
        return;
      }
    }
    if (!quiet) toast.push({ message: t("editor.saveFailed"), tone: "error" });
  }

  // The shared fields as the server has them, in the draft on screen and in the saved one: never an edit.
  function adoptShared(fresh: Entry) {
    const next = withSharedOf(draftRef.current, freshFields(fresh), unshared);
    if (next === draftRef.current) return;
    draftRef.current = next;
    setDraft(next);
    const saved = withSharedOf(JSON.parse(baseRef.current.snapshot) as Draft, freshFields(fresh), unshared);
    commit({ ...baseRef.current, snapshot: snapshotOf(saved) });
  }

  // The server's entry with the draft this editor knows: its version and state, and nothing of what is typed.
  function take(fresh: Entry) {
    calls.keep(fresh);
    adoptShared(fresh);
    applied(fresh);
    if (snapshotOf(draftRef.current) === baseRef.current.snapshot) setServerErrors(issueErrors(fresh));
  }
  function sameDraft(fresh: Entry): boolean {
    return serverDraft(fresh, unshared) === baseRef.current.server;
  }
  // For the calls that send the version: a publish elsewhere is no conflict (onFreshVersion).
  const fresher = { version: () => baseRef.current.version, read: () => calls.read(entry!.id), same: sameDraft, take };

  // One save of the newest draft with the newest version. The autosave hook calls it one at a time.
  async function persist() {
    if (!mayWrite()) return;
    await operation.current?.catch(() => undefined);
    const sent = draftRef.current;
    if (!isNew && snapshotOf(sent) === baseRef.current.snapshot) return;
    const found = blocking(validateDraft(sent, collection.fields, defs, slugFixed, homeType));
    setAttempted(true);
    setClientErrors(found);
    if (Object.keys(found).length > 0) {
      if (isNew) showErrors(found);
      throw new InvalidDraft();
    }
    try {
      if (isNew) {
        const chosen = phone ? starters.find((s) => s.id === starter) : undefined;
        const start = chosen ? docToBlocks({ type: "doc", content: starterNodes(chosen, defs) }) : [];
        const payload = (d: Draft) => payloadOf(d.blocks.length === 0 ? { ...d, blocks: start } : d, hasBlocks);
        let made = created.current;
        const first = made === null;
        if (made === null) {
          const entry = await calls.create(payload(sent), createLocale);
          made = created.current = { id: entry.id, version: entry.version, sent };
        }
        // What was typed while the page was being created goes to it before its editor opens.
        const next = draftRef.current;
        if (next !== made.sent) {
          const saved = await calls.update(made.id, payload(next), made.version);
          made = created.current = { id: made.id, version: saved.version, sent: next };
        } else if (!first) {
          return;
        }
        // The editor of the new address replaces this one; nothing is unsaved any more.
        guard.skip.current = true;
        if (first) toast.push({ message: t("editor.created", itemVars(collection)), tone: "success" });
        void navigate(`/c/${type}/${made.id}`, { replace: true });
        return;
      }
      const altsBefore = altSignature(JSON.parse(baseRef.current.snapshot));
      const server = (JSON.parse(baseRef.current.server) as Partial<Draft>).blocks;
      const body = payloadOf({ ...sent, blocks: clearedThemes(sent.blocks, server) }, hasBlocks);
      const saved = await outside.during(() => onFreshVersion((v) => calls.update(entry.id, withoutShared(body, unshared), v), fresher));
      // A filled alt (or another file) moves the library's Missing alt numbers and the menu's badge.
      if (altSignature(payloadOf(sent)) !== altsBefore) void refreshLibrary(client, site.id);
      // Block ids the server gave are kept, so the next save sends the same blocks.
      const untouched = draftRef.current === sent;
      const kept = withSharedOf({ ...sent, blocks: adoptIds(sent.blocks, saved.blocks) }, freshFields(saved), unshared);
      adoptShared(saved);
      commit({ ...stateOf(saved, me.id, unshared), snapshot: snapshotOf(kept) });
      // Only when nothing changed meanwhile; otherwise the queued save brings the newer answer.
      if (untouched) {
        canvas.current?.adoptIds(kept.blocks);
        setServerErrors(issueErrors(saved));
        setClientErrors({});
        setAttempted(false);
      }
    } catch (err) {
      fail(err, true);
      throw err;
    }
  }

  // Saves until nothing is left (an edit typed while a save was out goes too); false when a save failed.
  async function saveAll(): Promise<boolean> {
    for (let i = 0; i < 3; i++) {
      if (!(await autosave.flush())) return false;
      if (snapshotOf(draftRef.current) === baseRef.current.snapshot) return true;
    }
    return false;
  }

  // ---- Publishing ----
  // Runs one call that changes the entry's state, after the pending edits are saved.
  async function run(kind: Exclude<Busy, null>, call: () => Promise<void>) {
    if (busy || isNew) return;
    setBusy(kind);
    try {
      if (kind !== "discard" && kind !== "delete") {
        if (!(await autosave.flush())) {
          toast.push({ message: t("editor.notDone"), tone: "error" });
          return;
        }
      } else {
        await autosave.settle();
      }
      const pending = outside.during(call);
      operation.current = pending;
      try {
        await pending;
      } finally {
        operation.current = null;
      }
    } catch (err) {
      const pages = inUsePages(err);
      if (pages) setInUse(pages);
      else fail(err);
      // settle() dropped the wait for pending edits: schedule them again (a conflict keeps autosave stopped).
      if (!isNew && snapshotOf(draftRef.current) !== baseRef.current.snapshot) autosave.touch();
    } finally {
      setBusy(null);
    }
  }

  // The answer of a publish or unpublish: the draft itself is unchanged.
  const applied = (changed: Entry) => commit({ ...stateOf(changed, me.id, unshared), snapshot: baseRef.current.snapshot });

  // The answer of a schedule set or dropped. Those calls take no version, so the entry in it may hold someone else's
  // draft: then only the schedule is taken, and the draft is told of as one that was read.
  function scheduled(answer: Entry) {
    if (sameDraft(answer)) return applied(answer);
    commit({ ...baseRef.current, schedule: stateOf(answer, me.id, unshared).schedule });
    outside.fresh(answer);
  }

  const publish = (note: string | undefined) =>
    run("publish", async () => {
      // Published elsewhere meanwhile: there is nothing left to do.
      applied(
        await onFreshVersion(
          (v, fresh) => (fresh && fresh.status === "published" && !fresh.changed ? Promise.resolve(fresh) : calls.publish(entry!.id, v, note)),
          fresher,
        ),
      );
      setServerErrors({});
      toast.push({ message: t("editor.published", itemVars(collection)), tone: "success" });
    });

  const unpublish = () =>
    run("unpublish", async () => {
      applied(await onFreshVersion((v) => calls.unpublish(entry!.id, v), fresher));
      toast.push({ message: t("editor.unpublished", itemVars(collection)), tone: "success" });
    });

  async function notifyReady() {
    if (photoOnItsWay) return tellPhoto();
    await run("ready", async () => {
      try {
        await calls.readyToPublish(entry!.id);
        setReadyUntil(Date.now() + 5 * 60_000);
        toast.push({ message: t("editor.readyDone"), tone: "success" });
      } catch (err) {
        if (err instanceof ApiError) {
          if (err.status === 429) {
            const secs = err.retryAfter ?? 60;
            setReadyUntil(Date.now() + secs * 1000);
            const minutes = Math.ceil(secs / 60);
            toast.push({
              message: minutes > 1 ? t("editor.readyThrottled", { minutes }) : t("editor.readyThrottledSoon"),
              tone: "info",
            });
            return;
          }
          if (err.code === "notify_off") {
            toast.push({ message: t("editor.readyNoChannel"), tone: "error" });
            return;
          }
          if (err.code === "no_recipients") {
            toast.push({ message: t("editor.readyNoRecipients"), tone: "error" });
            return;
          }
          if (err.code === "notify_failed") {
            toast.push({ message: t("editor.readyFailed"), tone: "error" });
            return;
          }
        }
        throw err;
      }
    });
  }

  // The sheet's times, after the pending edits are saved (the server checks the saved draft). The sheet closes once
  // the schedule is set, and on a 422 about the draft: its problems then show on the fields, as a publish's do. A 422
  // about the times themselves goes back to the sheet, which shows it on those fields and keeps them.
  async function schedule(req: ScheduleSubmit) {
    let refused: unknown = null;
    await run("schedule", async () => {
      try {
        const res = await calls.schedule(entry!.id, req);
        const own = res.entries.find((e) => e.id === entry!.id) ?? res.entries[0];
        if (own) scheduled(own);
        setScheduling(false);
        const when = req.publishAt ?? req.unpublishAt;
        const done = when ? t(req.publishAt ? "schedule.done" : "schedule.doneUnpublish", { when: scheduleLabel(when, zone) }) : "";
        const skipped = res.skipped.length > 0 ? t("schedule.skipped", { items: skippedText(res.skipped) }) : "";
        toast.push({ message: [done, skipped].filter(Boolean).join("; "), tone: skipped ? "error" : "success" });
      } catch (err) {
        if (timeErrorsOf(err)) {
          refused = err;
          return;
        }
        if (err instanceof ApiError && err.status === 422) setScheduling(false);
        throw err;
      }
    });
    if (refused) throw refused;
  }

  // Cancel schedule drops everything pending; Dismiss drops the failed run's row.
  const unschedule = (actions: ("publish" | "unpublish")[], message?: string) =>
    run("schedule", async () => {
      for (const action of actions) scheduled(await calls.unschedule(entry!.id, action));
      if (message) toast.push({ message, tone: "success" });
    });

  async function discardChanges() {
    const ok = await confirm.confirm({
      title: t("editor.discardChangesTitle"),
      message: t("editor.discardChangesBody"),
      confirmLabel: t("editor.discardChanges"),
      destructive: true,
    });
    if (!ok) return;
    await run("discard", async () => {
      await calls.discard(entry!.id, baseRef.current.version);
      toast.push({ message: t("editor.discarded"), tone: "success" });
      // The draft is the live copy now: start again from it.
      await reload?.();
    });
  }

  async function deletePage() {
    if (existingLanguages(entry!).length > 1) {
      setAskDelete(true);
      return;
    }
    if (needsConfirm(entry!) || subterms > 0) {
      const ok = await confirm.confirm({
        title: t("delete.title", { title: crumbTitle }),
        message: subterms > 0 ? `${t("delete.body")} ${liftText(subterms, collection)}` : t("delete.body"),
        confirmLabel: t("delete.confirm"),
        destructive: true,
      });
      if (!ok) return;
    }
    await removePage(false);
  }

  // all: every language of the document. The toast with Undo outlives the editor.
  async function removePage(all: boolean) {
    const title = crumbTitle;
    const live = trashesLive(entry!, all);
    await run("delete", async () => {
      const trashId = await calls.remove(entry!.id, baseRef.current.version, all);
      // Nothing is unsaved in a page that is gone.
      guard.skip.current = true;
      moved({ type, trashId, title, live });
      // Its tab goes too (the languages' tabs as well when all of them went).
      const gone = [entry!.id, ...(all ? (entry!.languages ?? []).map((l) => l.id).filter((id) => id !== "") : [])];
      void navigate(listPath, { replace: true, state: { closeTabs: gone.map((id) => `${type}:${id}`) } });
    });
  }

  // SEO fields sit in a collapsed section: it opens (More with it, on an error there) before the scroll or jump.
  function showErrors(found: FieldErrors) {
    if (Object.keys(found).some(inSeo)) panel.show("seo");
    setScrollTick((n) => n + 1);
  }
  // Whether a field is one of the page details (the address, SEO, the fields the head does not have).
  function inDetails(pointer: string): boolean {
    if (pointer === "/slug" || inSeo(pointer)) return true;
    const name = pointer.startsWith("/fields/") ? tokens(pointer.slice("/fields".length))?.[0] : undefined;
    return name !== undefined && isObject(doc.rest?.["properties"]) && Object.hasOwn(doc.rest["properties"], name);
  }
  const opensForm = (pointer: string) => {
    const block = draftRef.current.blocks[blockIndexOf(pointer)];
    const type = blockType(block);
    return type !== undefined && Object.hasOwn(defs, type) && hasForm(defs[type]) && !isTextBlock(block, defs);
  };
  function goTo(pointer: string) {
    const jump = () => jumpTo(pointer, draftRef.current.blocks, root.current, canvas);
    if (phone) {
      // A block with a form takes the place of the screen shown now.
      if (opensForm(pointer)) return jump();
      if (!inDetails(pointer)) return layers.close(jump);
      panel.show(inSeo(pointer) ? "seo" : "document");
      if (inMore(pointer)) setMoreAsk((n) => n + 1);
      // The field is there once its screen and section are.
      const later = () => setTimeout(jump, 0);
      if (layer?.kind === "details") later();
      else layers.open({ kind: "details" }, later);
      return;
    }
    if (!inSeo(pointer)) return jump();
    panel.show("seo");
    if (inMore(pointer)) setMoreAsk((n) => n + 1);
    setTimeout(jump, 0);
  }

  // A field of the entry clicked in the preview: in the head (Split shows the lead from then on), or in the panel, which
  // opens for it. A field the entry does not have is left alone.
  const [showLead, setShowLead] = useState(false);
  const [fieldAsk, setFieldAsk] = useState<{ pointer: string } | null>(null);
  function focusField(pointer: string): boolean {
    const el = fieldAt(root.current, pointer);
    el?.focus();
    el?.scrollIntoView?.({ block: "center", behavior: "smooth" });
    return el !== undefined;
  }
  function fieldFromPreview(field: string) {
    const pointer = `/fields${field}`;
    view.inCanvas(() => {
      if (focusField(pointer)) return;
      const name = tokens(field)?.[0] ?? "";
      if (name === doc.lead?.name) setShowLead(true);
      else if (isObject(doc.rest?.["properties"]) && Object.hasOwn(doc.rest["properties"], name)) {
        panelRef.current.show("document");
        if (phone) return layers.open({ kind: "details" }, () => void focusField(pointer));
      } else return;
      setFieldAsk({ pointer });
    });
  }
  useEffect(() => {
    if (fieldAsk) focusField(fieldAsk.pointer);
  }, [fieldAsk]);

  // Scroll to the first marked field once the errors are on screen, or to the list when no field shows one.
  useEffect(() => {
    if (scrollTick === 0) return;
    // On a phone the screen on top holds the field.
    const field = root.current?.querySelector<HTMLElement>('[role="dialog"] [aria-invalid="true"]') ?? root.current?.querySelector<HTMLElement>('[aria-invalid="true"]');
    const target = field ?? listed.current;
    target?.scrollIntoView?.({ block: "center", behavior: "smooth" });
    field?.focus({ preventScroll: true });
  }, [scrollTick]);

  // The address the server gives now (a move of a term changes its nested address); the draft stays as it is.
  async function readAddress() {
    const fresh = await latest?.();
    if (fresh) commit({ ...baseRef.current, address: fresh.address });
  }

  // ---- View ----
  const titleValue = draft.fields[collection.titleField];
  const crumbTitle = (typeof titleValue === "string" && titleValue) || (isNew ? labelText(collection, "new", "editor.newTitle") : t("list.untitled"));

  // A global block that pages show: a publish or an unpublish changes them all, so it asks first.
  async function askThenPublish(note: string | undefined) {
    // Also from the note asked for by the failed schedule's banner.
    if (photoOnItsWay) return tellPhoto();
    if (isGlobal && shownOn > 0) {
      const ok = await confirm.confirm({
        title: t("globals.publishTitle", { title: crumbTitle }),
        message: shownOn === 1 ? t("globals.publishBodyOne") : t("globals.publishBody", { n: shownOn }),
        confirmLabel: t("editor.publish"),
      });
      if (!ok) return;
    }
    await publish(note);
  }
  async function askThenUnpublish() {
    if (isGlobal && shownOn > 0) {
      const ok = await confirm.confirm({
        title: t("globals.unpublishTitle", { title: crumbTitle }),
        message: shownOn === 1 ? t("globals.unpublishBodyOne") : t("globals.unpublishBody", { n: shownOn }),
        confirmLabel: t("editor.unpublish"),
        destructive: true,
      });
      if (!ok) return;
    }
    await unpublish();
  }
  const doc = docFields(collection.fields as Schema, collection.titleField, collection.descriptionField);
  const issues = !isNew && perms.publish ? base.issues : undefined;
  const warnings = !isNew && perms.publish ? base.warnings : undefined;
  const may = (ok: boolean, run: () => void) => (ok ? run : undefined);
  // The address as the public site has it: the server's for the saved slug (its language prefix, the type's rule, a
  // category's parents), with the slug being typed in place of the saved one; a new entry's from the type's base.
  const addressSrc = { address: isNew ? undefined : base.address, savedSlug: base.slug, locale: base.locale || defaultLocale, defaultLocale, urlMode: manifest.site.urlMode, base: baseOf(collection), home: homeType };
  const address = addressWith(addressSrc, draft.slug);
  const menus = manifest.permissions.includes("menus.edit") && (manifest.menuSlots ?? []).length > 0;
  // Times show in the site's zone. A pending publish turns the pill to Scheduled and the main part to its time.
  const zone = validZone(manifest.site.timeZone);
  const pending = base.schedule;
  const pendingActions = [...(pending?.publishAt ? ["publish" as const] : []), ...(pending?.unpublishAt ? ["unpublish" as const] : [])];
  // On a phone the panel that explains the problems is out of sight: Publish stays on and shows them.
  const publishDisabled = (!phone && base.issues.length > 0) || (busy !== null && busy !== "publish") || conflicts.conflict !== null || outside.changed || (live && !base.differs && !dirty);
  // A live page with nothing new schedules only its unpublish.
  const showPublish = !(live && !base.differs && !dirty);
  const existing = base.languages.filter((l) => l.id !== "" && l.status !== "missing");
  // A problem's line in the Schedule sheet names where it is, as the publish checklist does.
  const whereText = (pointer: string, message: string) => {
    const where = whereOf(pointer, draft.blocks, defs, locked);
    return where ? `${where}: ${message}` : message;
  };
  function reviewFailed() {
    if (base.issues.length > 0) openChecklist();
    else setNoting(true);
  }
  const langs = useLanguages({
    type,
    entryId: entry?.id,
    title: crumbTitle,
    base,
    dirty,
    canEdit,
    panel,
    act: (call) => run("languages", call),
    version: () => baseRef.current.version,
    applied,
    refresh: async () => {
      const fresh = await latest?.();
      if (fresh) commit({ ...baseRef.current, languages: fresh.languages ?? [] });
    },
  });

  const column = (
    <>
      <DocHead
        host={site.host}
        address={address}
        live={live}
        fields={draft.fields}
        titleField={collection.titleField}
        kind={labelText(collection, "singular", "editor.kind")}
        lead={doc.lead}
        onFields={setFields}
        errors={errors}
        readOnly={readOnly}
        compact={view.mode === "split"}
        showLead={showLead}
      />
      {unshown.length > 0 && <UnshownErrors ref={listed} pointers={unshown} errors={errors} blocks={draft.blocks} defs={defs} unavailable={locked} />}
      {hasBlocks && (
        <section aria-label={t("editor.blocks")}>
          <Canvas ref={canvas} initial={initial.blocks} defs={defs} siteThemes={manifest.site.themes} unavailable={unavailable} unsupported={unsupported} starters={starters} patterns={patterns} globals={canvasGlobals} errors={errors} readOnly={readOnly} onChange={setBlocks} onBlock={view.setSelected} marked={view.fromPreview} site={site.id} rows={view.mode === "edit" ? { limit: manifest.site.editorListItems ?? 5 } : undefined} phone={canvasPhone} />
        </section>
      )}
    </>
  );
  const side = phone || panel.open ? (
    <DocPanel
      phone={phone}
      type={type}
      entryId={entry?.id}
      restSchema={doc.rest}
      fields={draft.fields}
      onFields={setFields}
      slug={draft.slug}
      slugPrefix={addressHead(addressSrc) ?? "/"}
      onSlug={setSlug}
      errors={errors}
      readOnly={readOnly}
      shared={shared}
      slugFixed={slugFixed}
      homeType={homeType}
      liveSlug={live ? (base.liveSlug ?? base.slug) : undefined}
      history={base}
      issues={issues}
      warnings={warnings}
      whereOf={(pointer) => whereOf(pointer, draft.blocks, defs, locked)}
      onJump={goTo}
      state={panel}
    >
      {treeTerm && entry && <TermParentPanel type={type} doc={entry.docId} locale={entry.locale} state={panel} onMoved={() => void readAddress()} />}
      {doc.seo && (
        <SeoPanel
          schema={doc.seo}
          fields={draft.fields}
          onFields={setFields}
          titleField={collection.titleField}
          meta={doc.meta}
          blocks={draft.blocks}
          defs={defs}
          address={address ?? ""}
          home={isHome(draft.slug)}
          errors={errors}
          readOnly={readOnly}
          state={panel}
          moreAsk={moreAsk}
        />
      )}
      {langs.section}
      {menus && entry && <MenuPanel type={type} entryId={entry.id} locale={base.locale} title={crumbTitle} state={panel} />}
      {isGlobal && entry && <UsedOnPanel doc={entry.docId} state={panel} />}
    </DocPanel>
  ) : (
    <DocRail
      entryId={entry?.id}
      issues={issues}
      seo={doc.seo !== null}
      translations={Boolean(langs.section)}
      cover={coverField(doc.rest) ? { pid: coverPid(draft.fields) } : undefined}
      onOpen={panel.show}
    />
  );

  // Media fields and drops work in the entry's language.
  const mediaLocale = base.locale || manifest.site.defaultLocale;
  const kindLabel = labelText(collection, "singular", "editor.kind");
  const docId = entry?.docId;
  const mediaScope = useMemo(() => ({ locale: mediaLocale, doc: { title: crumbTitle, type: kindLabel, id: docId } }), [mediaLocale, crumbTitle, kindLabel, docId]);

  const preview =
    !isNew &&
    hasPreview && (
      <PreviewFrame
        type={type}
        entryId={entry.id}
        address={address ?? ""}
        savedAt={autosave.savedAt}
        highlight={view.selected === null ? null : { block: view.selected, label: labelOfBlock(draft.blocks, view.selected, defs) }}
        onSelect={view.selectFromPreview}
        onField={fieldFromPreview}
        onAction={readOnly || phone ? undefined : onBlockAction}
        full={view.mode === "preview"}
        onBack={() => view.setMode("edit")}
        phone={phone}
        theme={previewTheme}
        onTheme={(theme) => onPreviewTheme?.(theme)}
        onShare={canEdit ? () => setSharing(true) : undefined}
      />
    );
  // Photos uploaded on a phone land in their field also after its screen was left.
  const landing = usePhotoLanding({
    site: site.id,
    locale: mediaLocale,
    blockAt: (index) => blockId(draftRef.current.blocks[index]),
    read: (block) => {
      if (block === null) return draftRef.current.fields;
      const found = draftRef.current.blocks.find((b) => blockId(b) === block);
      return isObject(found) ? found["data"] : undefined;
    },
    write: (block, next) => {
      if (readOnly) return false;
      if (block !== null) return canvas.current?.setData(block, next) ?? false;
      setFields(next);
      return true;
    },
  });
  // The block screens of a phone; a read-only document has none.
  const listsBlocks = phone && hasBlocks && !readOnly && !isNew;
  const starting = phone && isNew;
  const blocksShown = listsBlocks && layer?.kind === "blocks";
  const adding = listsBlocks && layer?.kind === "add" ? layer.place : null;
  const covered = phone && (starting || openBlock !== null || layer?.kind === "details" || layer?.kind === "preview" || blocksShown || adding !== null || Boolean(langs.review));
  const rows = useMemo(() => (blocksShown ? blockRows(draft.blocks, defs, locked, canvasGlobals) : []), [blocksShown, draft.blocks, defs, locked, canvasGlobals]);
  const photoOnItsWay = phone && landing.busy;
  const tellPhoto = () => void toast.push({ message: t("media.landing.wait"), tone: "info" });
  // A tap on Publish on a phone: a photo still uploading is waited for; known problems are asked about again once what
  // was typed is saved, and what is left of them is shown.
  async function holdPublish(go: () => void) {
    if (photoOnItsWay) return tellPhoto();
    if (baseRef.current.issues.length > 0 && snapshotOf(draftRef.current) !== baseRef.current.snapshot) await saveAll();
    if (baseRef.current.issues.length > 0) openChecklist();
    else go();
  }
  const publishProps: EditorHeaderProps["publish"] =
    isNew || !perms.publish || outOfScope || outside.gone
      ? undefined
      : {
          label: live ? t("editor.publishChanges") : t("editor.publish"),
          // With a photo on its way there will be something to publish: the tap says to wait.
          disabled: publishDisabled && !photoOnItsWay,
          loading: busy === "publish" || busy === "schedule",
          onPublish: (note) => void askThenPublish(note),
          onUnpublish: may(live, () => void askThenUnpublish()),
          scheduled: pending?.publishAt ? scheduleLabel(pending.publishAt, zone) : undefined,
          onSchedule: may(conflicts.conflict === null && !outside.changed, () => setScheduling(true)),
          onCancelSchedule: may(pendingActions.length > 0, () => void unschedule(pendingActions, t("schedule.cancelled"))),
          noting,
          onNotingChange: setNoting,
        };
  const readyNoticeOn = (manifest.site as { readyNotice?: boolean }).readyNotice === true;
  const nothingToPublish = live && !base.differs && !dirty;
  const readyProps: EditorHeaderProps["ready"] =
    isNew || perms.publish || !canEdit || outside.gone || !readyNoticeOn
      ? undefined
      : {
          label: readyLocked ? t("editor.readySent") : t("editor.readyToPublish"),
          disabled: readyLocked || (busy !== null && busy !== "ready") || conflicts.conflict !== null || outside.changed || (nothingToPublish && !photoOnItsWay),
          loading: busy === "ready",
          onSend: () => void notifyReady(),
        };
  const actions: EditorHeaderProps["actions"] =
    isNew || outside.gone
      ? {}
      : {
          onShare: may(canEdit && hasPreview, () => setSharing(true)),
          onHistory: () => void navigate(`/c/${type}/${entry.id}/history`),
          onDiscard: may(live && canEdit && (base.differs || dirty), () => void discardChanges()),
          onDelete: may(perms.delete && (!live || perms.publish) && !slugFixed && !outOfScope, () => void deletePage()),
        };
  const saveProps = isNew && !readOnly ? { loading: autosave.state === "saving", onSave: () => void autosave.flush() } : undefined;
  const indicator = !isNew && <SaveIndicator state={autosave.state} savedAt={autosave.savedAt} onRetry={() => void autosave.flush()} />;

  return (
    <MediaScopeContext value={mediaScope}>
    <PhotoLandingContext value={phone ? landing : null}>
    <div ref={root} className={styles.page}>
      {/* Always there, so the canvas never moves in the tree; what lies under a screen of a phone is out of reach. */}
      <div className={styles.under} inert={covered}>
        {phone ? (
          <PhoneHeader
            back={listPath}
            indicator={indicator}
            languages={langs.chips}
            format={
              text?.format ? (
                <FormatButtons
                  on={text.format}
                  onBold={() => canvas.current?.format("bold")}
                  onItalic={() => canvas.current?.format("italic")}
                  onLink={() => canvas.current?.format("link")}
                />
              ) : undefined
            }
            plus={
              text &&
              !text.format && (
                <IconButton
                  label={t("editor.phone.addHere")}
                  icon={<Plus size={20} />}
                  onPointerDown={(e) => e.preventDefault()}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => layers.open({ kind: "add", place: canvas.current?.caretPlace() ?? { at: "end" } })}
                />
              )
            }
            undo={
              text && (
                <IconButton
                  label={t("editor.undo")}
                  icon={<Undo2 size={20} />}
                  disabled={!text.undo}
                  // The text keeps the focus, and with it the keyboard.
                  onPointerDown={(e) => e.preventDefault()}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => canvas.current?.undo()}
                />
              )
            }
            onPreview={may(!isNew && hasPreview, () => view.setMode("preview"))}
            onDetails={() => {
              panel.show("document");
              layers.open({ kind: "details" });
            }}
            seo={doc.seo !== null}
            publish={publishProps}
            ready={readyProps}
            onHold={(go) => void holdPublish(go)}
            save={saveProps}
            actions={actions}
          />
        ) : (
          <EditorHeader
            collection={{ label: collection.label, to: listPath }}
            title={crumbTitle}
            status={isNew ? undefined : pending?.publishAt ? "scheduled" : pillOf({ status: base.status, changed: base.differs || dirty })}
            badge={langs.badge}
            indicator={indicator}
            languages={langs.chips}
            sideBySide={translation && base.sourceLocale !== "" && entry ? `/c/${type}/${entry.id}/translate` : undefined}
            mode={isNew || !hasPreview ? undefined : { value: view.mode, onChange: view.setMode }}
            media={readOnly || !manifest.permissions.includes("media.upload") ? undefined : { open: drawer.open, onToggle: drawer.toggle }}
            onOpenWindow={may(!isNew && canEdit && hasPreview, () => void openInTab())}
            publish={publishProps}
            ready={readyProps}
            save={saveProps}
            actions={actions}
          />
        )}
        {!isNew && pending && <ScheduledNote schedule={pending} zone={zone} />}
        {!outside.gone && conflicts.banner}
        {outside.banner}
        {!isNew && perms.publish && pending?.failed && (
          <ScheduleFailed failed={pending.failed} zone={zone} busy={busy === "schedule"} onReview={reviewFailed} onDismiss={() => void unschedule([pending.failed!.action])} />
        )}
        {langs.banner}
        {!canEdit && <InlineAlert tone="info">{t(outOfScope ? "editor.readOnlyLocale" : "editor.readOnly")}</InlineAlert>}
        {isNew && createLocale !== lang && (
          <InlineAlert tone="info">{t("editor.newInDefault", { locale: createLocale, lang })}</InlineAlert>
        )}
        <Stage
          type={type}
          mode={view.mode}
          editor={column}
          panel={langs.review ?? side}
          drawer={phone ? undefined : drawer.element}
          preview={preview}
          phone={phone}
        />
        {listsBlocks && (
          <BlockDock
            onAdd={() => layers.open({ kind: "add", place: { at: "end" } })}
            onBlocks={() => {
              blocksScroll.current = 0;
              layers.open({ kind: "blocks" });
            }}
          />
        )}
      </div>
      {starting && (
        <NewDocument
          heading={labelText(collection, "new", "editor.newTitle")}
          onBack={() => void navigate(listPath, { replace: true })}
          // A field to blame is told at the field: only a save that did not get through is told here.
          status={autosave.state === "offline" || (autosave.state === "failed" && !isRefusal(autosave.error)) ? <SaveIndicator state={autosave.state} savedAt={null} onRetry={() => void autosave.flush()} /> : undefined}
          notice={createLocale !== lang ? t("editor.newInDefault", { locale: createLocale, lang }) : undefined}
          problems={Object.entries(errors).flatMap(([pointer, message]) => (pointer === "/slug" || pointer === titlePointer ? [] : [message]))}
          title={typeof titleValue === "string" ? titleValue : ""}
          titlePointer={titlePointer}
          titleError={errors[titlePointer]}
          onTitle={(title) => setFields({ ...draft.fields, [collection.titleField]: title })}
          slug={draft.slug}
          slugPrefix={addressHead(addressSrc) ?? "/"}
          slugError={errors["/slug"]}
          onSlug={setSlug}
          // Text typed at a wider screen is the start already.
          starters={hasBlocks && draft.blocks.length === 0 ? starters : []}
          starter={starter}
          onStarter={setStarter}
          creating={autosave.state === "saving"}
          onCreate={() => void autosave.flush()}
        />
      )}
      {adding && (
        <AddBlock items={slashItems(defs)} rows={patternRowsOf(defs, patterns, canvasGlobals?.list)} site={site.id} onPick={(pick) => addPicked(pick, adding)} onBack={() => layers.close()} />
      )}
      {blocksShown && (
        <BlocksScreen
          rows={rows}
          canUndo={undoable}
          scroll={blocksScroll}
          onBack={() => layers.close()}
          onShow={(index) => layers.closeAll(() => canvas.current?.show(index))}
          onMove={(index, by) => canvas.current?.move(index, by)}
          onDuplicate={(index) => canvas.current?.duplicate(index)}
          onDelete={(index) => deleteFromList(index, rows[index]?.name ?? "")}
          onAdd={(place) => layers.open({ kind: "add", place }, undefined, true)}
          onUndo={() => canvas.current?.undo({ focus: false })}
        />
      )}
      {openBlock && (
        <LayerScreen title={labelOfBlock(draft.blocks, openBlock.id, defs)} status={indicator} onBack={() => layers.close()}>
          <div ref={setBlockHost} className={phoneStyles.form} />
        </LayerScreen>
      )}
      {layer?.kind === "details" && (
        <LayerScreen title={t("doc.panel")} status={indicator} onBack={() => layers.close()}>
          {side}
        </LayerScreen>
      )}
      {layer?.kind === "preview" && preview && (
        <LayerScreen title={t("preview.mode.preview")} onBack={() => layers.close()}>
          {preview}
        </LayerScreen>
      )}
      {phone && langs.review && (
        <LayerScreen title={t("lang.review")} onBack={langs.closeReview}>
          {langs.review}
        </LayerScreen>
      )}
      {!isNew && hasPreview && (
        <ShareDialog open={sharing} onClose={() => setSharing(false)} type={type} entryId={entry.id} title={crumbTitle}
          theme={previewTheme} />
      )}
      {scheduling && entry && (
        <ScheduleSheet
          title={crumbTitle}
          problems={showPublish && base.issues.length > 0 ? [{ id: entry.id, title: crumbTitle, issues: base.issues.map((issue) => ({ ...issue, message: whereText(issue.pointer, issue.message) })) }] : []}
          ready={showPublish && base.issues.length > 0 ? 0 : 1}
          showPublish={showPublish}
          languagesChoice={existing.length > 1}
          locale={base.locale}
          languageCount={existing.length}
          zone={zone}
          address={address ? `${site.host}${address}` : undefined}
          current={pending ?? undefined}
          onSubmit={schedule}
          onClose={() => setScheduling(false)}
          onFix={(_, pointer) => {
            setScheduling(false);
            goTo(pointer);
          }}
        />
      )}
      {langs.dialog}
      {confirm.dialog}
      {inUse && <InUseDialog pages={inUse} onClose={() => setInUse(null)} />}
      {askDelete && entry && (
        <DeleteEntryDialog
          entry={entry}
          title={crumbTitle}
          lift={subterms > 0 ? liftText(subterms, collection) : ""}
          onClose={() => setAskDelete(false)}
          onDelete={async (all) => {
            setAskDelete(false);
            await removePage(all);
          }}
        />
      )}
      {guard.dialog}
    </div>
    </PhotoLandingContext>
    </MediaScopeContext>
  );
}
