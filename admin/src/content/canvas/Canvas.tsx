import type { Editor } from "@tiptap/core";
import type { Node as PMNode } from "@tiptap/pm/model";
import { closeHistory } from "@tiptap/pm/history";
import { NodeSelection, TextSelection } from "@tiptap/pm/state";
import { EditorContent, useEditor, useEditorState } from "@tiptap/react";
import { GripVertical, Plus } from "lucide-react";
import type { DragEvent, MouseEvent, Ref } from "react";
import { useCallback, useEffect, useImperativeHandle, useMemo, useRef, useState } from "react";
import { LinkDialog } from "../../forms/inline/InlineEditor";
import type { DocRef, FileRef } from "../../forms/inline/spans";
import type { FieldErrors } from "../../forms/SchemaForm";
import { t, tOr } from "../../i18n/t";
import { Menu } from "../../ui";
import type { DraggedMedia } from "../../media/drag";
import type { BlockDef, PatternDef, StarterDef, UnavailableDef, UnsupportedDef } from "../draft";
import type { CanvasGlobals } from "../globals";
import { patternSummary } from "../globals";
import { blockId, blockIndexOf, blockType } from "../draft";
import type { Removed } from "./blockMenu";
import { blockMenuItems, deleteBlock, duplicateBlock, moveBlock, posOf, putBackBlock, takeBlock } from "./blockMenu";
import { CanvasContext, hasForm } from "./BlockNode";
import type { CanvasCtx } from "./BlockNode";
import { blocksToDoc, docToBlocks, headingLevels, LIST_NODE, newBlockId, TEXT_NODE, textKindOf } from "./convert";
import { DocrefPicker } from "./DocrefPicker";
import { FileLinkPicker } from "./FileLinkPicker";
import type { Pick, Place } from "./insert";
import { isBlankNode, nodesOf, rangeOf } from "./insert";
import { ADOPT_IDS } from "./keepCards";
import { useMediaDrop } from "./mediaDrop";
import { canvasExtensions, invalidBlocksKey, markedBlockKey } from "./schema";
import { recentBlocks, rememberBlock } from "./recentBlocks";
import { cardSummary } from "./cardSummary";
import { usedOn } from "./GlobalCard";
import { SaveGlobalDialog } from "./SaveGlobalDialog";
import { SlashMenu, patternRows, pickOfRow, slashKey, slashSections } from "./SlashMenu";
import { EmptyHint, starterNodes } from "./Starters";
import type { PatternRow, SlashItem, SlashTab } from "./SlashMenu";
import { clampLeft, lineBox, toolbarTop } from "./place";
import { Toolbar } from "./Toolbar";
import styles from "./canvas.module.css";

export interface CanvasHandle {
  // Takes the block ids of the server's copy of the same blocks, without an undo step.
  adoptIds: (blocks: unknown[]) => void;
  // Selects the block with this id (a card opens) and scrolls to it, or to the field of its data at the pointer; false
  // when there is none.
  select: (id: string, field?: string) => boolean;
  // A new paragraph above the block with "/" typed, so the block menu opens there.
  insertAbove: (id: string) => boolean;
  // Selects the block and opens its block menu.
  openMenu: (id: string) => boolean;
  remove: (id: string) => boolean;
  // The block type's label ("Hero"), or null when there is no such block.
  labelOf: (id: string) => string | null;
  // Files from the media drawer as image blocks after the caret's block (several: "Make them one gallery?").
  insertMedia: (files: DraggedMedia[]) => void;
  // Replaces the data of a card as one undo step, the selection kept; false when the card is gone.
  setData: (id: string, data: unknown) => boolean;
  // Takes back the last change; the text gets the focus unless told otherwise.
  undo: (opts?: { focus?: boolean }) => void;
  // ---- For a phone's screens: none of these but focusBlock touches the focus, so the keyboard stays as it is. ----
  // Adds a block, a pattern or a global block. The first new block's place and id, and what comes next: type into it
  // (text), fill in its fields (form) or just see it (shown); null when the site does not offer it.
  insert: (pick: Pick, place: Place) => { index: number; id: string; kind: "text" | "form" | "shown" } | null;
  // Puts the caret at the end of a text block.
  focusBlock: (index: number) => void;
  // Selects the block and scrolls to it.
  show: (index: number) => void;
  move: (index: number, by: -1 | 1) => void;
  duplicate: (index: number) => void;
  // Deletes the block and returns what putBack needs.
  take: (index: number) => Removed | null;
  putBack: (removed: Removed) => void;
  // Turns a mark of the selected text on or off; link asks for the address.
  format: (mark: "bold" | "italic" | "link") => void;
}

export interface CanvasProps {
  // The blocks the canvas starts from; later changes come from the canvas itself.
  initial: unknown[];
  defs: Record<string, BlockDef>;
  // Block types of the other compiled themes (the manifest's unavailableBlocks): locked cards, Delete only.
  unavailable?: Record<string, UnavailableDef>;
  // Module block types the site's theme does not render (the manifest's unsupportedBlocks): locked cards, Delete only.
  unsupported?: Record<string, UnsupportedDef>;
  // The site theme's page starters for this content type: offered on an empty page.
  starters?: StarterDef[];
  // The site theme's block patterns this content type can hold: the "/" menu's Patterns tab, inserted as copies.
  patterns?: PatternDef[];
  // The site's global blocks (the Patterns tab, reference cards, Save as global block); undefined: none.
  globals?: CanvasGlobals;
  // Keyed by pointer into the entry (/blocks/2/data/title).
  errors: FieldErrors;
  readOnly: boolean;
  onChange: (blocks: unknown[]) => void;
  // The id of the block the selection is in, after it changes.
  onBlock?: (id: string | null) => void;
  // The block picked in the preview: ringed and labelled until the selection moves on.
  marked?: string | null;
  // The site, for the "/" menu's Recent group (kept per site in this browser); undefined: no Recent.
  site?: number;
  // Edit mode: closed cards list their fields, `limit` list items each (0: all); undefined: no rows.
  rows?: { limit: number };
  // A phone: the text is edited in place, a card's form is a screen of the editor's. Undefined: a desktop.
  phone?: CanvasPhone;
  ref?: Ref<CanvasHandle>;
}

export interface CanvasPhone {
  // The block whose screen shows, with the field asked for.
  openBlock: string | null;
  field?: string;
  onOpen: (id: string, field?: string) => void;
  // Where that screen takes the form.
  host: HTMLElement | null;
  // While the text has the focus; null otherwise.
  onText?: (state: TextState | null) => void;
  // Whether there is something to undo, focused or not.
  onUndoable?: (can: boolean) => void;
}

// What the selected text already is.
export interface TextFormat {
  bold: boolean;
  italic: boolean;
  link: boolean;
}

export interface TextState {
  // There is something to undo.
  undo: boolean;
  // Null while no text is selected.
  format: TextFormat | null;
}

// Block type of each text node.
const TEXT_BLOCK: Record<string, string> = {
  ...Object.fromEntries(Object.entries(TEXT_NODE).map(([type, node]) => [node, type])),
  [LIST_NODE.bullet]: "list",
  [LIST_NODE.number]: "list",
};
const HINTS: Record<string, string> = { heading: "#", quote: ">", code: "```" };
const LIST_HINTS = { bullet: "-", number: "1." } as const;
// The slash menu's width (canvas.module.css .slash).
const SLASH_W = 340;
// Height of the gutter controls, centred on a block's first line.
const GUTTER_H = 24;
// The ring of the block picked in the preview stands this far off the text.
const RING_GAP = 5;

// Index of the top-level block with this id, or -1.
function indexOfId(doc: PMNode, id: string): number {
  let at = -1;
  doc.forEach((node, _pos, i) => {
    if (at < 0 && node.attrs["id"] === id) at = i;
  });
  return at;
}

function typeOfNode(node: PMNode): string | undefined {
  if (node.type.name === "openholmBlock") return typeof node.attrs["type"] === "string" ? node.attrs["type"] : undefined;
  return TEXT_BLOCK[node.type.name];
}

// Locked block types by type: another theme's (unavailable) and those the theme does not render (unsupported).
type Locked = Record<string, { label: string }>;

function labelOfNode(node: PMNode, defs: Record<string, BlockDef>, locked: Locked = NONE): string {
  const type = typeOfNode(node);
  if (type !== undefined && !Object.hasOwn(defs, type) && Object.hasOwn(locked, type)) return locked[type]!.label;
  return (type !== undefined && Object.hasOwn(defs, type) ? defs[type]?.label : type) ?? t("editor.block.unknown");
}

// A block of another theme or one the theme does not render: kept whole, and Delete is the only thing to do with it.
function isOtherTheme(node: PMNode, defs: Record<string, BlockDef>, locked: Locked): boolean {
  const type = node.attrs["type"];
  return node.type.name === "openholmBlock" && node.attrs["raw"] === null && typeof type === "string" && !Object.hasOwn(defs, type) && Object.hasOwn(locked, type);
}

const NONE: Record<string, UnavailableDef> = {};
const NO_UNSUPPORTED: Record<string, UnsupportedDef> = {};
const NO_STARTERS: StarterDef[] = [];
const NO_PATTERNS: PatternDef[] = [];

// The reference block type of a collection: the block of kind global, if it offers one.
function globalTypeOf(defs: Record<string, BlockDef>): string | undefined {
  return Object.keys(defs).find((type) => defs[type]!.kind === "global");
}

// True when the document holds no block: nothing, or only the empty paragraphs the caret waits in.
function isBlank(doc: PMNode): boolean {
  let blank = true;
  doc.forEach((node) => {
    if (blank && !isBlankNode(node)) blank = false;
  });
  return blank;
}

// A paragraph with "/" typed at `at`, so the block menu opens: "+" puts it below a block, the preview's tag above.
function slashParagraph(ed: Editor, at: number) {
  const { state, view } = ed;
  const tr = state.tr.insert(at, state.schema.nodes["paragraph"]!.create(null, state.schema.text("/")));
  view.dispatch(tr.setSelection(TextSelection.create(tr.doc, at + 2)).scrollIntoView());
  view.focus();
}

// What follows is an undo step of its own, however soon after the last change.
function ownStep(ed: Editor) {
  ed.view.dispatch(closeHistory(ed.state.tr));
}

// Text of one block is selected, and it may carry marks.
function textSelected(ed: Editor): boolean {
  const sel = ed.state.selection;
  const { $from } = sel;
  return sel instanceof TextSelection && !sel.empty && $from.parent.isTextblock && !$from.parent.type.spec.code && $from.sameParent(sel.$to);
}

interface Slash {
  from: number;
  to: number;
  query: string;
}

// "/" typed at the start of a paragraph opens the block menu; the text after it filters.
function slashAt(editor: Editor): Slash | null {
  const sel = editor.state.selection;
  if (!sel.empty || !(sel instanceof TextSelection)) return null;
  const { $from } = sel;
  if ($from.depth !== 1 || $from.parent.type.name !== "paragraph") return null;
  const m = /^\/([^\s/]*)$/.exec($from.parent.textBetween(0, $from.parentOffset));
  return m ? { from: $from.start(), to: $from.pos, query: m[1] ?? "" } : null;
}

// One TipTap document for the whole entry body: one top-level node per block.
export function Canvas({ initial, defs, unavailable = NONE, unsupported = NO_UNSUPPORTED, starters = NO_STARTERS, patterns = NO_PATTERNS, globals, errors, readOnly, onChange, onBlock, marked = null, site, rows, phone, ref }: CanvasProps) {
  const lockedTypes: Locked = useMemo(() => ({ ...unavailable, ...unsupported }), [unavailable, unsupported]);
  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;
  const onBlockRef = useRef(onBlock);
  onBlockRef.current = onBlock;
  const [open, setOpen] = useState<ReadonlySet<string>>(() => new Set());
  const [focus, setFocus] = useState<CanvasCtx["focus"]>(null);
  const focused = useCallback(() => setFocus(null), []);
  const phoneRef = useRef(phone);
  phoneRef.current = phone;
  const toggle = useCallback((id: string) => {
    if (phoneRef.current) {
      phoneRef.current.onOpen(id);
      return;
    }
    setOpen((s) => {
      const next = new Set(s);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  }, []);
  // Key handling of the slash menu and block moves; read on every key so it sees the current state.
  const keyRef = useRef<(e: KeyboardEvent) => boolean>(() => false);
  // True while the menu is open on a paragraph "+" or Insert above put in: Escape takes it away while it is only "/".
  const stray = useRef(false);
  // "Save as global block" for the block at index (CanvasCtx.saveGlobalAt), set on every render.
  const saveGlobalAtRef = useRef<(index: number) => (() => void) | undefined>(() => undefined);
  const wrap = useRef<HTMLDivElement>(null);
  // Media drops (useMediaDrop); read on every event so they see the current editor.
  const dropRef = useRef<ReturnType<typeof useMediaDrop>["handleDOMEvents"] | null>(null);

  const [extensions] = useState(() => canvasExtensions({ defs, onOpenCard: toggle, keepCards: () => phoneRef.current !== undefined }));
  const editor = useEditor({
    extensions,
    content: blocksToDoc(initial, defs),
    editable: !readOnly,
    editorProps: {
      attributes: { role: "textbox", "aria-multiline": "true", "aria-label": t("editor.canvas"), class: styles.prose ?? "" },
      handleKeyDown: (_view, event) => keyRef.current(event),
      handleDOMEvents: {
        dragover: (view, event) => dropRef.current?.dragover(view, event) ?? false,
        dragleave: (view, event) => dropRef.current?.dragleave(view, event) ?? false,
        drop: (view, event) => dropRef.current?.drop(view, event) ?? false,
      },
    },
    onUpdate: ({ editor: e }) => onChangeRef.current(docToBlocks(e.getJSON())),
  });

  useEffect(() => {
    editor?.setEditable(!readOnly, false);
  }, [editor, readOnly]);

  const media = useMediaDrop(editor, defs, readOnly, (ids) => setOpen((o) => new Set([...o, ...ids])));
  dropRef.current = media.handleDOMEvents;
  const insertRef = useRef(media.insertAtCaret);
  insertRef.current = media.insertAtCaret;

  // Blocks with errors get a red mark, and their cards open (during render, so the marked field is on screen
  // when the editor screen scrolls to it).
  const errorKey = Object.keys(errors).join("\n");
  const [seenErrors, setSeenErrors] = useState("");
  if (editor && errorKey !== seenErrors) {
    setSeenErrors(errorKey);
    const bad = new Set(Object.keys(errors).map(blockIndexOf));
    const ids: string[] = [];
    editor.state.doc.forEach((node, _pos, i) => {
      if (bad.has(i) && node.type.name === "openholmBlock" && typeof node.attrs["id"] === "string") ids.push(node.attrs["id"]);
    });
    if (!phone && ids.some((id) => !open.has(id))) setOpen(new Set([...open, ...ids]));
  }
  useEffect(() => {
    if (!editor) return;
    const bad = new Set(Object.keys(errors).map(blockIndexOf).filter((i) => i >= 0));
    editor.view.dispatch(editor.state.tr.setMeta(invalidBlocksKey, bad).setMeta("addToHistory", false));
  }, [editor, errorKey]);

  useEffect(() => {
    if (editor) editor.view.dispatch(editor.state.tr.setMeta(markedBlockKey, marked).setMeta("addToHistory", false));
  }, [editor, marked]);

  const [hover, setHover] = useState<number | null>(null);
  const [menuOpen, setMenuOpen] = useState(false);

  // Selects the block with this id (a card opens) and scrolls to it; a card then focuses the field, when one is given.
  function selectBlock(id: string, field?: string): boolean {
    const index = editor ? indexOfId(editor.state.doc, id) : -1;
    if (!editor || index < 0) return false;
    const { doc } = editor.state;
    const at = posOf(doc, index);
    const node = doc.child(index);
    // A text block takes the caret (a list in its first item); a card is selected.
    const sel = node.isAtom ? NodeSelection.create(doc, at) : TextSelection.near(doc.resolve(at + 1));
    editor.view.dispatch(editor.state.tr.setSelection(sel));
    if (phone && node.type.name === "openholmBlock") {
      // Its screen opens over the text; a card without a form is only shown. The keyboard stays away.
      if (node.attrs["raw"] === null && hasForm(defs[String(node.attrs["type"])])) phone.onOpen(id, field);
      const card = editor.view.nodeDOM(at);
      if (card instanceof HTMLElement) card.scrollIntoView?.({ block: "center" });
      return true;
    }
    if (node.type.name === "openholmBlock") setOpen((s) => (s.has(id) ? s : new Set([...s, id])));
    setFocus(field !== undefined && node.type.name === "openholmBlock" ? { id, field } : null);
    editor.view.focus();
    const dom = editor.view.nodeDOM(at);
    if (dom instanceof HTMLElement) dom.scrollIntoView?.({ block: "center", behavior: "smooth" });
    return true;
  }

  useImperativeHandle(
    ref,
    () => ({
      adoptIds(blocks) {
        if (!editor) return;
        const { doc } = editor.state;
        const tr = editor.state.tr;
        blocks.forEach((block, i) => {
          if (i >= doc.childCount) return;
          const node = doc.child(i);
          const id = blockId(block);
          if (id !== undefined && node.attrs["id"] !== id && (node.attrs["raw"] ?? null) === null && typeOfNode(node) === blockType(block)) {
            tr.setNodeAttribute(posOf(doc, i), "id", id);
          }
        });
        if (tr.docChanged) editor.view.dispatch(tr.setMeta("addToHistory", false).setMeta(ADOPT_IDS, true));
      },
      select: (id, field) => selectBlock(id, field),
      insertAbove(id) {
        const at = editor && !readOnly ? indexOfId(editor.state.doc, id) : -1;
        if (!editor || at < 0) return false;
        slashParagraph(editor, posOf(editor.state.doc, at));
        stray.current = true;
        return true;
      },
      openMenu(id) {
        if (readOnly || !selectBlock(id)) return false;
        setHover(null);
        setMenuOpen(true);
        return true;
      },
      remove(id) {
        const at = editor && !readOnly ? indexOfId(editor.state.doc, id) : -1;
        if (!editor || at < 0) return false;
        deleteBlock(editor, at);
        return true;
      },
      labelOf(id) {
        const at = editor ? indexOfId(editor.state.doc, id) : -1;
        return editor && at >= 0 ? labelOfNode(editor.state.doc.child(at), defs, lockedTypes) : null;
      },
      insertMedia: (files) => insertRef.current(files),
      setData(id, data) {
        const at = editor && !readOnly ? indexOfId(editor.state.doc, id) : -1;
        if (!editor || at < 0 || editor.state.doc.child(at).type.name !== "openholmBlock") return false;
        // Closed on both sides: neither the typing before it nor the one after joins this step.
        editor.view.dispatch(closeHistory(editor.state.tr.setNodeAttribute(posOf(editor.state.doc, at), "data", data)));
        editor.view.dispatch(closeHistory(editor.state.tr));
        return true;
      },
      undo(opts) {
        if (opts?.focus === false) editor?.commands.undo();
        else editor?.chain().focus().undo().run();
      },
      insert(pick, place) {
        if (!editor || readOnly) return null;
        const { state, view } = editor;
        const nodes = nodesOf(pick, state.schema, defs, patterns, globalTypeOf(defs));
        const first = nodes[0];
        if (!first) return null;
        const { from, to } = rangeOf(state.doc, place);
        // Closed on both sides: the typing around it is not part of this step.
        const tr = closeHistory(state.tr).replaceWith(from, to, nodes);
        const index = tr.doc.resolve(from).index(0);
        // Text can go on right after a card at the end.
        if (tr.doc.lastChild?.type.name === "openholmBlock") tr.insert(tr.doc.content.size, state.schema.nodes["paragraph"]!.create());
        view.dispatch(tr);
        view.dispatch(closeHistory(editor.state.tr));
        if (pick.kind === "block" && site !== undefined) rememberBlock(site, slashKey(pick.item));
        const type = String(first.attrs["type"]);
        const kind = pick.kind !== "block" ? "shown" : first.type.name !== "openholmBlock" ? "text" : hasForm(defs[type]) ? "form" : "shown";
        return { index, id: String(first.attrs["id"]), kind };
      },
      focusBlock(index) {
        if (!editor || index < 0 || index >= editor.state.doc.childCount) return;
        const { doc } = editor.state;
        const end = posOf(doc, index) + doc.child(index).nodeSize - 1;
        editor.view.dispatch(editor.state.tr.setSelection(TextSelection.near(doc.resolve(end), -1)).scrollIntoView());
        editor.view.focus();
      },
      show(index) {
        if (!editor || index < 0 || index >= editor.state.doc.childCount) return;
        const { doc } = editor.state;
        const at = posOf(doc, index);
        const sel = doc.child(index).isAtom ? NodeSelection.create(doc, at) : TextSelection.near(doc.resolve(at + 1));
        editor.view.dispatch(editor.state.tr.setSelection(sel));
        const dom = editor.view.nodeDOM(at);
        if (dom instanceof HTMLElement) dom.scrollIntoView?.({ block: "center" });
      },
      move(index, by) {
        if (!editor || readOnly) return;
        ownStep(editor);
        moveBlock(editor, index, index + by, false);
      },
      duplicate(index) {
        if (!editor || readOnly || index < 0 || index >= editor.state.doc.childCount) return;
        ownStep(editor);
        duplicateBlock(editor, index);
      },
      take(index) {
        if (!editor || readOnly) return null;
        ownStep(editor);
        return takeBlock(editor, index);
      },
      putBack(removed) {
        if (!editor || readOnly) return;
        ownStep(editor);
        putBackBlock(editor, removed);
      },
      format(mark) {
        if (!editor || readOnly) return;
        if (mark !== "link") {
          editor.chain().focus().toggleMark(mark).run();
          return;
        }
        setLinkHref(editor.getAttributes("link")["href"] as string | undefined);
        setLinkOpen(true);
      },
    }),
    [editor, readOnly, defs, lockedTypes, phone, patterns, site],
  );

  const ui = useEditorState({
    editor,
    selector: ({ editor: e }) => {
      if (!e) return null;
      const sel = e.state.selection;
      const { $from } = sel;
      const index = Math.min($from.index(0), e.state.doc.childCount - 1);
      const id = e.state.doc.child(index).attrs["id"];
      return {
        index,
        block: typeof id === "string" ? id : null,
        slash: slashAt(e),
        text: textSelected(e),
        from: sel.from,
        // Re-renders the handle when blocks come and go.
        size: e.state.doc.content.size,
      };
    },
  });

  // Reported on changes only: the caret a fresh editor starts with is not a choice.
  const ready = ui !== null;
  const block = ui?.block ?? null;
  const lastBlock = useRef<string | null | undefined>(undefined);
  useEffect(() => {
    if (!ready || block === lastBlock.current) return;
    const first = lastBlock.current === undefined;
    lastBlock.current = block;
    if (!first) onBlockRef.current?.(block);
  }, [ready, block]);

  // Undo and the format of the selected text stand in the document's header on a phone, while the text has the focus.
  const onPhone = phone !== undefined;
  const said = useEditorState({
    editor,
    selector: ({ editor: e }) => (e?.isFocused ? { undo: e.can().undo(), text: textSelected(e), bold: e.isActive("bold"), italic: e.isActive("italic"), link: e.isActive("link") } : null),
  });
  useEffect(() => {
    if (!onPhone) return;
    phoneRef.current?.onText?.(said === null || readOnly ? null : { undo: said.undo, format: said.text ? { bold: said.bold, italic: said.italic, link: said.link } : null });
  }, [onPhone, readOnly, said]);
  const undoable = useEditorState({ editor, selector: ({ editor: e }) => e?.can().undo() ?? false });
  useEffect(() => {
    if (onPhone) phoneRef.current?.onUndoable?.(undoable === true);
  }, [onPhone, undoable]);

  const [dismissed, setDismissed] = useState<number | null>(null);
  const [active, setActive] = useState(0);
  const [linkOpen, setLinkOpen] = useState(false);
  const [linkHref, setLinkHref] = useState<string>();
  const [docrefOpen, setDocrefOpen] = useState(false);
  const [docref, setDocref] = useState<DocRef>();
  const [fileOpen, setFileOpen] = useState(false);
  const [fileRef, setFileRef] = useState<FileRef>();

  const items: SlashItem[] = useMemo(
    () =>
      Object.entries(defs).flatMap(([type, def]): SlashItem[] => {
        // The reference to a global block comes from the Patterns tab.
        if (def.kind === "global") return [];
        const kind = textKindOf(type, defs);
        // The list block has an entry for each style.
        // A text block without a declared group stays with the text.
        const look = { icon: def.icon, group: def.group ?? (kind ? "text" : "sections") } as const;
        if (kind === "list") {
          return [
            { type, style: "bullet", label: t("editor.list.bullet"), hint: LIST_HINTS.bullet, ...look },
            // Numbers get their own icon, so the two entries tell apart.
            { type, style: "number", label: t("editor.list.number"), hint: LIST_HINTS.number, ...look, icon: "list-ordered" },
          ];
        }
        return [{ type, label: def.label, hint: kind ? HINTS[type] : undefined, ...look }];
      }),
    [defs],
  );
  // On a phone "/" is a character like any other.
  const slash = !phone && ui?.slash && ui.slash.from !== dismissed ? ui.slash : null;
  const [tab, setTab] = useState<SlashTab>("blocks");
  const [saving, setSaving] = useState<{ from: number; to: number; name: string } | null>(null);
  const globalType = globalTypeOf(defs);
  // The Patterns tab: the site's global blocks (when the type can place one), then the theme's patterns.
  const allRows: PatternRow[] = useMemo(() => {
    const out: PatternRow[] = [];
    if (globalType !== undefined) {
      for (const g of globals?.list ?? []) {
        out.push({ key: `global:${g.doc}`, label: g.title, sub: [patternSummary(g.blocks, defs), usedOn(g.uses)].filter(Boolean).join(" · "), global: true });
      }
    }
    for (const p of patterns) {
      out.push({ key: `pattern:${p.id}`, label: tOr(p.label, p.label), sub: p.description ? tOr(p.description, p.description) : patternSummary(p.blocks, defs), global: false });
    }
    return out;
  }, [globalType, globals?.list, patterns, defs]);
  const hasPatterns = allRows.length > 0;
  const shownTab: SlashTab = hasPatterns ? tab : "blocks";
  // A pick is remembered for the next time the menu opens.
  const recent = slash && site !== undefined ? recentBlocks(site) : [];
  const sections = slash ? slashSections(items, slash.query, recent) : [];
  const rowsShown = slash && shownTab === "patterns" ? patternRows(allRows, slash.query) : [];
  const shown: (SlashItem | PatternRow)[] = shownTab === "patterns" ? rowsShown : sections.flatMap((s) => s.items);
  const query = slash?.query;
  useEffect(() => setActive(0), [query, shownTab]);
  useEffect(() => {
    if (!ui?.slash) {
      setDismissed(null);
      setTab("blocks");
      stray.current = false;
    }
  }, [ui?.slash]);

  const pendingOf = media.pendingOf;
  const rowLimit = phone ? undefined : rows?.limit;
  const host = phone?.host ?? null;
  // The open card, and the field to focus in it: the phone's screen says which; a desktop keeps its own set.
  const openBlock = phone && host ? phone.openBlock : null;
  const phoneField = phone?.field;
  const openCards = useMemo(() => (onPhone ? new Set(openBlock === null ? [] : [openBlock]) : open), [onPhone, openBlock, open]);
  const focusCard = useMemo(
    () => (onPhone ? (openBlock !== null && phoneField !== undefined ? { id: openBlock, field: phoneField } : null) : focus),
    [onPhone, openBlock, phoneField, focus],
  );
  const ctx: CanvasCtx = useMemo(
    () => ({ defs, unavailable, unsupported, errors, readOnly, open: openCards, toggle, marked, pendingOf, rows: rowLimit === undefined ? null : { limit: rowLimit }, focus: focusCard, focused, globals, saveGlobalAt: (index: number) => saveGlobalAtRef.current(index), phone: onPhone ? { host } : null }),
    [defs, unavailable, unsupported, errors, readOnly, openCards, toggle, marked, pendingOf, rowLimit, focusCard, focused, globals, onPhone, host],
  );

  if (!editor || !ui) return null;
  const ed = editor;

  // The blocks "Save as global block" takes for the block at index: those the selection covers when it covers this one
  // and another, else this one alone; undefined when one of them cannot go into a global block (a locked block, a
  // reference) or there is no saving here.
  function saveRange(index: number): { from: number; to: number } | undefined {
    if (readOnly || !globals?.save) return undefined;
    const { doc, selection } = ed.state;
    const a = doc.resolve(selection.from).index(0);
    const b = Math.max(a, doc.resolve(Math.max(selection.from, selection.to - 1)).index(0));
    const [from, to] = index >= a && index <= b && b > a ? [a, b] : [index, index];
    for (let i = from; i <= to; i++) {
      const n = doc.child(i);
      if (n.type.name !== "openholmBlock") continue;
      const type = n.attrs["type"];
      if (n.attrs["raw"] !== null || typeof type !== "string" || !Object.hasOwn(defs, type) || defs[type]!.kind === "global") return undefined;
    }
    return { from, to };
  }

  // The name a new global block starts with: the first block's summary, else its label.
  function nameOf(index: number): string {
    const n = ed.state.doc.child(index);
    const type = typeOfNode(n);
    const def = type !== undefined && Object.hasOwn(defs, type) ? defs[type] : undefined;
    const text = n.type.name === "openholmBlock" ? (def ? cardSummary(def.schema, n.attrs["data"]) : "") : n.textContent;
    return (text.trim() || def?.label || "").slice(0, 200);
  }

  saveGlobalAtRef.current = (index) => {
    const range = saveRange(index);
    return range ? () => setSaving({ ...range, name: nameOf(range.from) }) : undefined;
  };

  // Saves the blocks from..to as a global block, then puts one reference in their place (one undo step).
  async function saveGlobal(from: number, to: number, name: string) {
    const { doc } = ed.state;
    const nodes: PMNode[] = [];
    for (let i = from; i <= to; i++) nodes.push(doc.child(i));
    const blocks = docToBlocks({ type: "doc", content: nodes.map((n) => n.toJSON()) });
    const docId = await globals!.save!(name, blocks);
    setSaving(null);
    const cur = ed.state.doc;
    // The blocks changed meanwhile (an edit, a collaborator's reload): the page is left as it is; the global block
    // stays in the list and can be placed from the Patterns tab.
    if (to >= cur.childCount || nodes.some((n, i) => cur.child(from + i) !== n)) return;
    const start = posOf(cur, from);
    const end = posOf(cur, to) + cur.child(to).nodeSize;
    const card = ed.schema.nodes["openholmBlock"]!.create({ id: newBlockId(), type: globalType ?? "global", data: { doc: docId } });
    ed.view.dispatch(ed.state.tr.replaceWith(start, end, card).scrollIntoView());
  }

  // Puts nodes in place of "/query": in the paragraph's place when it is empty, below it otherwise, in one transaction.
  function place(nodes: PMNode[]) {
    if (!slash || nodes.length === 0) return;
    let tr = ed.state.tr.delete(slash.from, slash.to);
    const $p = tr.doc.resolve(slash.from);
    const start = $p.before(1);
    const end = start + $p.parent.nodeSize;
    const empty = $p.parent.content.size === 0;
    const at = empty ? start : end;
    tr = empty ? tr.replaceWith(start, end, nodes) : tr.insert(end, nodes);
    const size = nodes.reduce((n, node) => n + node.nodeSize, 0);
    // Text can go on right after a card at the end.
    if (at + size === tr.doc.content.size && nodes[nodes.length - 1]!.type.name === "openholmBlock") tr = tr.insert(tr.doc.content.size, ed.schema.nodes["paragraph"]!.create());
    tr = tr.setSelection(TextSelection.near(tr.doc.resolve(Math.min(at + size, tr.doc.content.size)), -1));
    ed.view.dispatch(tr.scrollIntoView());
    ed.view.focus();
  }

  // A Patterns row picked: a theme pattern goes in as copies with fresh ids, a global block as one reference.
  function pickRow(row: PatternRow) {
    place(nodesOf(pickOfRow(row), ed.schema, defs, patterns, globalType));
  }

  // Click under the last block: a paragraph to type into.
  function addTail(e: MouseEvent) {
    e.preventDefault();
    const { state, view } = ed;
    const last = state.doc.lastChild;
    if (!(last?.type.name === "paragraph" && last.content.size === 0)) {
      view.dispatch(state.tr.insert(state.doc.content.size, state.schema.nodes["paragraph"]!.create()));
    }
    ed.commands.focus("end");
  }

  // Replaces "/query" with the block picked: text blocks turn the paragraph into that kind, cards take its place
  // when it is empty and go below it otherwise.
  function pick(item: SlashItem) {
    const { type } = item;
    if (!slash) return;
    if (site !== undefined) rememberBlock(site, slashKey(item));
    const def = defs[type];
    if (!def) return;
    const { view } = ed;
    let tr = ed.state.tr.delete(slash.from, slash.to);
    const $p = tr.doc.resolve(slash.from);
    const para = $p.parent;
    const start = $p.before(1);
    const end = start + para.nodeSize;
    const empty = para.content.size === 0;
    const kind = textKindOf(type, defs);
    const schema = ed.schema;
    if (kind === "list") {
      const list = nodesOf({ kind: "block", item }, schema, defs, patterns)[0]!;
      tr = empty ? tr.replaceWith(start, end, list) : tr.insert(end, list);
      // The caret goes into the first item.
      tr = tr.setSelection(TextSelection.create(tr.doc, (empty ? start : end) + 2));
    } else if (kind) {
      const nodeType = schema.nodes[TEXT_NODE[kind]]!;
      const attrs = kind === "heading" ? { level: headingLevels(def)[0] } : null;
      if (empty) tr = tr.setBlockType(start, end, nodeType, attrs);
      else {
        tr = tr.insert(end, nodeType.create(attrs));
        tr = tr.setSelection(TextSelection.create(tr.doc, end + 1));
      }
    } else {
      const card = nodesOf({ kind: "block", item }, schema, defs, patterns)[0]!;
      const at = empty ? start : end;
      tr = empty ? tr.replaceWith(start, end, card) : tr.insert(end, card);
      // Text can go on right after the card.
      if (at + card.nodeSize === tr.doc.content.size) tr = tr.insert(tr.doc.content.size, schema.nodes["paragraph"]!.create());
      tr = tr.setSelection(NodeSelection.create(tr.doc, at));
      setOpen((s) => new Set([...s, String(card.attrs["id"])]));
    }
    view.dispatch(tr.scrollIntoView());
    view.focus();
  }

  // A starter takes the place of the empty page in one transaction: one undo step brings the empty page back.
  function insertStarter(starter: StarterDef) {
    if (readOnly || !isBlank(ed.state.doc)) return;
    const { state, view } = ed;
    const nodes = starterNodes(starter, defs).map((n) => ed.schema.nodeFromJSON(n));
    if (nodes.length === 0) return;
    // Text can go on right after a card at the end.
    if (nodes[nodes.length - 1]!.type.name === "openholmBlock") nodes.push(ed.schema.nodes["paragraph"]!.create());
    const tr = state.tr.replaceWith(0, state.doc.content.size, nodes);
    tr.setSelection(TextSelection.near(tr.doc.resolve(tr.doc.content.size), -1));
    view.dispatch(tr.scrollIntoView());
    view.focus();
  }

  // Escape, or "Keep as text" when nothing matches: the menu closes and the text stays.
  function closeSlash() {
    if (!slash) return;
    const { $from } = ed.state.selection;
    if (stray.current && $from.parent.textContent === "/") {
      // Nothing typed into the paragraph "+" added: it goes away with the menu.
      ed.view.dispatch(ed.state.tr.delete($from.before(1), $from.after(1)));
      return;
    }
    setDismissed(slash.from);
  }

  // The idle line under the last block: a paragraph at the end with the "/" menu open.
  function addFromIdle() {
    slashParagraph(ed, ed.state.doc.content.size);
    stray.current = true;
  }

  keyRef.current = (e) => {
    if (slash) {
      const n = shown.length;
      switch (e.key) {
        case "ArrowDown":
          if (n > 0) setActive((a) => (a + 1) % n);
          return true;
        case "ArrowUp":
          if (n > 0) setActive((a) => (a - 1 + n) % n);
          return true;
        case "Enter":
        case "Tab": {
          const item = shown[Math.min(active, n - 1)];
          if (!item) return false;
          if (shownTab === "patterns") pickRow(item as PatternRow);
          else pick(item as SlashItem);
          return true;
        }
        case "Escape":
          closeSlash();
          return true;
      }
    }
    if (e.altKey && !e.metaKey && !e.ctrlKey && !e.shiftKey && (e.key === "ArrowUp" || e.key === "ArrowDown")) {
      moveBlock(ed, ui.index, ui.index + (e.key === "ArrowUp" ? -1 : 1));
      return true;
    }
    return false;
  };

  // ---- Drag handle ----
  function onDragStart(e: DragEvent, index: number) {
    const { view } = ed;
    const pos = posOf(view.state.doc, index);
    const sel = NodeSelection.create(view.state.doc, pos);
    view.dispatch(view.state.tr.setSelection(sel));
    // ProseMirror's own drop handling moves the slice (and deletes the source node).
    (view as unknown as { dragging: unknown }).dragging = { slice: sel.content(), move: true, node: sel };
    const dom = view.nodeDOM(pos);
    if (dom instanceof HTMLElement) e.dataTransfer.setDragImage(dom, 0, 0);
    e.dataTransfer.effectAllowed = "move";
    e.dataTransfer.setData("text/plain", sel.node.textContent);
  }

  function onDragEnd() {
    // A drop outside the canvas leaves the drag state behind.
    window.setTimeout(() => {
      (ed.view as unknown as { dragging: unknown }).dragging = null;
    }, 50);
  }

  function onMouseMove(e: MouseEvent) {
    // The gutter stays on its block while that block's menu is open.
    if (menuOpen) return;
    const root = ed.view.dom;
    let el = e.target as Element | null;
    while (el && el.parentElement !== root) el = el.parentElement;
    if (!el) return;
    try {
      setHover(ed.state.doc.resolve(ed.view.posAtDOM(el, 0)).index(0));
    } catch {
      // Not a block (a cursor widget): keep the handle where it is.
    }
  }

  // Positions inside the canvas box; zero where there is no layout (tests).
  function boxAt(pos: number): { top: number; bottom: number; left: number } {
    try {
      const c = ed.view.coordsAtPos(pos);
      const box = wrap.current?.getBoundingClientRect();
      return { top: c.top - (box?.top ?? 0), bottom: c.bottom - (box?.top ?? 0), left: c.left - (box?.left ?? 0) };
    } catch {
      return { top: 0, bottom: 0, left: 0 };
    }
  }

  // The line box around the caret at pos, in the canvas box.
  function lineAt(pos: number) {
    const glyph = boxAt(pos);
    let lh = Number.NaN;
    try {
      const { node } = ed.view.domAtPos(pos);
      const el = node instanceof Element ? node : node.parentElement;
      if (el) lh = Number.parseFloat(getComputedStyle(el).lineHeight);
    } catch {
      // No DOM for the position: the glyph box stands in.
    }
    return { ...lineBox(glyph.top, glyph.bottom, lh), left: glyph.left };
  }

  // The top of the visible part of the editor (its scrolling ancestor, else the window) in the canvas box.
  function visibleTop(): number {
    const box = wrap.current;
    if (!box) return 0;
    let el = box.parentElement;
    while (el && !/(auto|scroll)/.test(getComputedStyle(el).overflowY)) el = el.parentElement;
    return (el ? el.getBoundingClientRect().top : 0) - box.getBoundingClientRect().top;
  }

  // Top of a block in the canvas box, and the height of its first line.
  function blockBox(index: number): { top: number; line: number } {
    const dom = ed.view.nodeDOM(posOf(ed.state.doc, index));
    if (!(dom instanceof HTMLElement)) return { top: 0, line: GUTTER_H };
    const line = Number.parseFloat(getComputedStyle(dom).lineHeight);
    return { top: dom.offsetTop, line: Number.isFinite(line) ? line : GUTTER_H };
  }

  const { doc } = ed.state;
  const current = Math.min(hover ?? ui.index, doc.childCount - 1);
  const node = doc.child(current);
  const label = labelOfNode(node, defs, lockedTypes);
  const otherTheme = isOtherTheme(node, defs, lockedTypes);
  const at = blockBox(current);
  const gutterTop = at.top + Math.max(0, (at.line - GUTTER_H) / 2);
  const locked = node.type.name === "openholmBlock" && (node.attrs["raw"] !== null || !Object.hasOwn(defs, String(node.attrs["type"])));
  const caret = boxAt(ui.from);
  const width = wrap.current?.clientWidth ?? 0;
  // Cards say "Selected in preview" in their header; text blocks get the words on their ring.
  const markedAt = marked ? indexOfId(doc, marked) : -1;
  const markedText = markedAt >= 0 && doc.child(markedAt).type.name !== "openholmBlock" ? blockBox(markedAt).top - RING_GAP : null;

  return (
    <CanvasContext.Provider value={ctx}>
      <div ref={wrap} className={styles.canvas} onMouseMove={onMouseMove} onMouseLeave={() => {
          if (!menuOpen) setHover(null);
        }}>
        {!readOnly && !phone && (
          // Beside the block, left of the text column: "+" and the handle, which drags or opens the menu.
          <div data-gutter="" className={styles.gutter} style={{ top: gutterTop }}>
            <button
              type="button"
              className={styles.add}
              aria-label={t("editor.block.add")}
              title={t("editor.block.add")}
              onClick={() => {
                slashParagraph(ed, posOf(doc, current) + node.nodeSize);
                stray.current = true;
              }}
            >
              <Plus size={16} aria-hidden="true" />
            </button>
            <Menu
              label={t("editor.block.actions", { block: label })}
              align="start"
              open={menuOpen}
              onOpenChange={setMenuOpen}
              trigger={<GripVertical size={16} aria-hidden="true" />}
              triggerProps={{
                className: styles.handle,
                title: t("editor.block.handle"),
                draggable: true,
                onDragStart: (e) => onDragStart(e, current),
                onDragEnd,
              }}
              items={blockMenuItems(ed, current, { locked, otherTheme, saveGlobal: otherTheme ? undefined : saveGlobalAtRef.current(current) })}
            />
          </div>
        )}
        {markedText !== null && (
          <span className={styles.markedLabel} style={{ top: markedText }}>
            {t("editor.selectedInPreview")}
          </span>
        )}
        <EditorContent editor={editor} className={styles.surface} />
        {!readOnly && !phone && isBlank(doc) && <EmptyHint starters={starters} top={blockBox(0).top} onPick={insertStarter} />}
        {media.overlay}
        {!readOnly && !phone && (
          <div className={styles.tail} onMouseDown={addTail}>
            {!isBlank(doc) && (
              <button
                type="button"
                className={styles.idle}
                onMouseDown={(e) => {
                  e.preventDefault();
                  e.stopPropagation();
                }}
                onClick={addFromIdle}
              >
                <span className={styles.idleSlash}>/</span> {t("editor.slash.idle")}
              </button>
            )}
          </div>
        )}
        {!readOnly && slash && slash.query === "" && (
          <span className={styles.slashPlaceholder} style={{ top: caret.top, left: caret.left + 4 }} aria-hidden="true">
            {t("editor.slash.placeholder")}
          </span>
        )}
        {!readOnly && slash && (
          <SlashMenu
            sections={sections}
            query={slash.query}
            active={active}
            top={caret.bottom + 4}
            left={clampLeft(caret.left, SLASH_W, width)}
            onPick={pick}
            onHover={setActive}
            onKeep={closeSlash}
            tabs={hasPatterns ? { tab: shownTab, rows: rowsShown, onTab: setTab, onPickRow: pickRow } : undefined}
          />
        )}
        {!readOnly && !phone && ui.text && !linkOpen && !docrefOpen && !fileOpen && (
          <Toolbar
            editor={editor}
            top={toolbarTop(lineAt(ui.from), visibleTop())}
            left={caret.left}
            bound={width}
            onLink={() => {
              setLinkHref(ed.getAttributes("link")["href"] as string | undefined);
              setLinkOpen(true);
            }}
            onDocref={() => {
              const a = ed.getAttributes("docref") as { type?: string; doc?: string };
              setDocref(a.type && a.doc ? { type: a.type, doc: a.doc } : undefined);
              setDocrefOpen(true);
            }}
            onFile={() => {
              const id = ed.getAttributes("mediaref")["id"] as string | undefined;
              setFileRef(id ? { id } : undefined);
              setFileOpen(true);
            }}
          />
        )}
      </div>
      {saving && <SaveGlobalDialog name={saving.name} onClose={() => setSaving(null)} onSave={(name) => saveGlobal(saving.from, saving.to, name)} />}
      <LinkDialog
        open={linkOpen}
        initial={linkHref}
        onClose={() => setLinkOpen(false)}
        onApply={(href) => {
          ed.chain().focus().extendMarkRange("link").setLink({ href }).run();
          setLinkOpen(false);
        }}
        onRemove={() => {
          ed.chain().focus().extendMarkRange("link").unsetLink().run();
          setLinkOpen(false);
        }}
      />
      <DocrefPicker
        open={docrefOpen}
        current={docref}
        onClose={() => setDocrefOpen(false)}
        onPick={(r) => {
          ed.chain().focus().extendMarkRange("docref").setMark("docref", r).run();
          setDocrefOpen(false);
        }}
        onRemove={() => {
          ed.chain().focus().extendMarkRange("docref").unsetMark("docref").run();
          setDocrefOpen(false);
        }}
      />
      <FileLinkPicker
        open={fileOpen}
        current={fileRef}
        onClose={() => setFileOpen(false)}
        onPick={(r) => {
          ed.chain().focus().extendMarkRange("mediaref").setMark("mediaref", r).run();
          setFileOpen(false);
        }}
        onRemove={() => {
          ed.chain().focus().extendMarkRange("mediaref").unsetMark("mediaref").run();
          setFileOpen(false);
        }}
      />
    </CanvasContext.Provider>
  );
}
