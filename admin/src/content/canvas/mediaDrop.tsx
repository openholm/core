import type { Editor } from "@tiptap/core";
import type { Node as PMNode } from "@tiptap/pm/model";
import { NodeSelection } from "@tiptap/pm/state";
import type { EditorView } from "@tiptap/pm/view";
import { useCallback, useEffect, useRef, useState } from "react";
import { resolveSchema } from "../../forms/resolve";
import type { Schema } from "../../forms/SchemaForm";
import { t } from "../../i18n/t";
import type { MediaItem, MediaKind, Refusal } from "../../media/api";
import { isPicture, splitFiles } from "../../media/api";
import type { DraggedMedia } from "../../media/drag";
import { carriesFiles, carriesMedia, defaultAlt, draggedKinds, readMediaDrag } from "../../media/drag";
import { Refusals } from "../../media/Refusal";
import { useMediaScope } from "../../media/scope";
import { uploadQueue, useAlive, useUploadStates } from "../../media/useUpload";
import { Button } from "../../ui";
import type { BlockDef } from "../draft";
import { newBlockId } from "./convert";
import { markPending, unmarkPending } from "./pendingUploads";
import styles from "./canvas.module.css";

// The block types a drop creates: one picture each, or several in one gallery.
const IMAGE = "image";
const GALLERY = "gallery";

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

// The property of a block's schema that holds one media value (list false) or a list of them (list true), with
// the kinds it takes; null when the block has none.
export function mediaSlot(def: BlockDef | undefined, list: boolean): { name: string; types: MediaKind[] } | null {
  const root = isObject(def?.schema) ? resolveSchema(def.schema as Schema, def.schema as Schema) : null;
  const props = root && isObject(root["properties"]) ? root["properties"] : {};
  for (const [name, raw] of Object.entries(props)) {
    let s = resolveSchema(def!.schema as Schema, raw);
    if (list) s = s && s["type"] === "array" ? resolveSchema(def!.schema as Schema, s["items"]) : null;
    if (!s || s["x-openholm-widget"] !== "media") continue;
    const media = isObject(s["x-openholm-media"]) ? s["x-openholm-media"] : {};
    const types = Array.isArray(media["types"]) ? media["types"].filter((k): k is MediaKind => typeof k === "string") : (["image"] as MediaKind[]);
    return { name, types };
  }
  return null;
}

function posOf(doc: PMNode, index: number): number {
  let pos = 0;
  for (let i = 0; i < index && i < doc.childCount; i++) pos += doc.child(i).nodeSize;
  return pos;
}

// Where the top-level block with this id starts, or -1.
function posOfId(doc: PMNode, id: string): number {
  let at = -1;
  doc.forEach((node, pos) => {
    if (at < 0 && node.attrs["id"] === id) at = pos;
  });
  return at;
}

// The boundary between top-level blocks nearest to the drop: from the pointer, else after the block under the
// target, else the end.
function dropBoundary(view: EditorView, e: DragEvent): number {
  const { doc } = view.state;
  const at = view.posAtCoords({ left: e.clientX, top: e.clientY });
  if (at) {
    const $p = doc.resolve(at.pos);
    if ($p.depth === 0) return at.pos;
    const index = $p.index(0);
    const start = posOf(doc, index);
    const size = doc.child(index).nodeSize;
    return at.pos - start < size / 2 ? start : start + size;
  }
  let el = e.target instanceof Node ? e.target : null;
  while (el && el.parentNode !== view.dom) el = el.parentNode;
  if (el) {
    try {
      const index = doc.resolve(view.posAtDOM(el, 0)).index(0);
      return posOf(doc, index) + doc.child(index).nodeSize;
    } catch {
      // Not a block: the end.
    }
  }
  return doc.content.size;
}

// One image block per entry at pos, in order (an entry without a file: an empty block an upload fills later);
// returns their ids.
function insertImages(ed: Editor, pos: number, files: (DraggedMedia | null)[], defs: Record<string, BlockDef>): string[] {
  const slot = mediaSlot(defs[IMAGE], false);
  const type = ed.schema.nodes["openholmBlock"];
  if (!slot || !type) return [];
  const nodes = files.map((f) => type.create({ id: newBlockId(), type: IMAGE, data: f ? { [slot.name]: { id: f.pid, alt: f.alt } } : {} }));
  if (nodes.length === 0) return [];
  const at = Math.min(pos, ed.state.doc.content.size);
  const tr = ed.state.tr.insert(at, nodes);
  tr.setSelection(NodeSelection.create(tr.doc, at));
  ed.view.dispatch(tr.scrollIntoView());
  return nodes.map((n) => n.attrs["id"] as string);
}

// An image block no file is in yet.
function isEmptyImage(node: PMNode): boolean {
  const data = node.attrs["data"] as Record<string, unknown> | null;
  return node.attrs["type"] === IMAGE && Object.keys(data ?? {}).length === 0;
}

// The media value of the image block id, if it has one.
function valueOf(ed: Editor, id: string, defs: Record<string, BlockDef>): { id: string; alt: string } | null {
  const slot = mediaSlot(defs[IMAGE], false);
  const at = posOfId(ed.state.doc, id);
  if (!slot || at < 0) return null;
  const data = ed.state.doc.nodeAt(at)?.attrs["data"] as Record<string, unknown> | null;
  const v = data?.[slot.name] as { id?: unknown; alt?: unknown } | undefined;
  return typeof v?.id === "string" && v.id !== "" ? { id: v.id, alt: typeof v.alt === "string" ? v.alt : "" } : null;
}

// The image blocks ids, in this order, become one gallery where the first of them is; the others go.
function mergeIntoGallery(ed: Editor, ids: string[], defs: Record<string, BlockDef>): boolean {
  const gallery = mediaSlot(defs[GALLERY], true);
  const type = ed.schema.nodes["openholmBlock"];
  if (!gallery || !type) return false;
  const items = ids.map((id) => valueOf(ed, id, defs));
  if (items.some((v) => v === null)) return false;
  const { doc } = ed.state;
  const spots = ids.map((id) => posOfId(doc, id)).sort((a, b) => b - a);
  const first = spots[spots.length - 1]!;
  let tr = ed.state.tr;
  for (const at of spots) {
    if (at === first) continue;
    tr = tr.delete(at, at + doc.nodeAt(at)!.nodeSize);
  }
  const node = type.create({ id: newBlockId(), type: GALLERY, data: { [gallery.name]: items } });
  tr = tr.replaceWith(first, first + doc.nodeAt(first)!.nodeSize, node);
  ed.view.dispatch(tr.setSelection(NodeSelection.create(tr.doc, first)));
  return true;
}

interface Ask {
  ids: string[];
  top: number;
}

// Files from one drop of the computer's files: the blocks made for them and their uploads.
interface Batch {
  blocks: string[];
  uploads: number[];
  top: number;
}

// Drops of media into the canvas: a drawer file or a file from the computer
// becomes an image block at the drop point. A file from the computer gets its block at once, showing the upload
// (Retry or Remove when it fails); refused files are named there. Several pictures ask "Make them one gallery?"
// once every upload has settled. Drops onto a media field inside a card are the field's.
export function useMediaDrop(editor: Editor | null, defs: Record<string, BlockDef>, readOnly: boolean, onOpen: (ids: string[]) => void) {
  const scope = useMediaScope();
  const [line, setLine] = useState<number | null>(null);
  const [ask, setAsk] = useState<Ask | null>(null);
  const [refused, setRefused] = useState<{ list: Refusal[]; top: number } | null>(null);
  // Block id → the upload filling it.
  const [pending, setPending] = useState<Record<string, number>>({});
  const [batches, setBatches] = useState<Batch[]>([]);
  const alive = useAlive();
  // Only the uploads this canvas started: other uploads (a cover, the picker) and progress do not render it.
  const tracked = [...new Set([...Object.values(pending), ...batches.flatMap((b) => b.uploads)])];
  const states = useUploadStates(tracked);
  // A drag that ends anywhere else leaves no line behind.
  useEffect(() => {
    const clear = () => setLine(null);
    window.addEventListener("dragend", clear);
    window.addEventListener("drop", clear);
    return () => {
      window.removeEventListener("dragend", clear);
      window.removeEventListener("drop", clear);
    };
  }, []);
  const image = mediaSlot(defs[IMAGE], false);
  const galleryTypes = mediaSlot(defs[GALLERY], true)?.types ?? null;
  const can = !readOnly && editor !== null && image !== null;

  // An upload ended or went away: its block stops showing it; a batch whose uploads all settled (in, failed,
  // waiting on "Use existing", cancelled) offers a gallery of the blocks that got their file.
  useEffect(() => {
    if (!editor) return;
    const list = uploadQueue().snapshot();
    const state = (id: number) => list.find((u) => u.id === id)?.state;
    const gone = Object.entries(pending).filter(([, id]) => state(id) === undefined || state(id) === "done");
    if (gone.length > 0) {
      setPending((p) => {
        const next = { ...p };
        for (const [block] of gone) delete next[block];
        return next;
      });
    }
    const settled = batches.filter((b) => b.uploads.every((id) => state(id) !== "queued" && state(id) !== "uploading"));
    if (settled.length === 0) return;
    setBatches((bs) => bs.filter((b) => !settled.includes(b)));
    for (const b of settled) {
      const filled = b.blocks.filter((id) => {
        const v = valueOf(editor, id, defs);
        return v !== null;
      });
      if (filled.length >= 2 && galleryTypes) setAsk({ ids: filled, top: b.top });
    }
  }, [states, pending, batches, editor, defs, galleryTypes]);

  // The top of the boundary in the canvas box (zero without layout).
  function topOf(view: EditorView, pos: number): number {
    try {
      const box = view.dom.parentElement?.parentElement?.getBoundingClientRect();
      return view.coordsAtPos(pos).top - (box?.top ?? 0);
    } catch {
      return 0;
    }
  }

  // Drawer files at pos (a boundary), the pictures of them; several a gallery takes: offer it.
  function place(pos: number, files: DraggedMedia[]) {
    if (!editor || !image) return;
    const ok = files.filter((f) => image.types.includes(f.kind));
    const ids = insertImages(editor, pos, ok, defs);
    if (ids.length >= 2 && galleryTypes && ok.every((f) => galleryTypes.includes(f.kind))) setAsk({ ids, top: topOf(editor.view, pos) });
  }

  // The file of an upload goes into its block, with its default alt text in the entry's language; not an undo
  // step, so Ctrl+Z never empties the block again. A file the core found to be of another kind than the browser
  // said is refused where it was dropped, and its empty block goes.
  function fill(block: string, it: MediaItem, top: number) {
    if (!alive.current || !editor || editor.isDestroyed || !image || !scope) return;
    const at = posOfId(editor.state.doc, block);
    if (at < 0) return;
    unmarkPending([block]);
    const node = editor.state.doc.nodeAt(at)!;
    if (!image.types.includes(it.kind)) {
      setRefused((r) => ({ list: [...(r?.list ?? []), { name: it.name, types: image.types }], top: r?.top ?? top }));
      editor.view.dispatch(editor.state.tr.delete(at, at + node.nodeSize).setMeta("addToHistory", false));
      return;
    }
    const data = { ...(node.attrs["data"] as Record<string, unknown>), [image.name]: { id: it.pid, alt: defaultAlt(it, scope.locale) } };
    editor.view.dispatch(editor.state.tr.setNodeAttribute(at, "data", data).setMeta("addToHistory", false));
  }

  // Files from the computer at pos: a block each now, filled as its upload ends; the refused ones are named.
  function uploadAt(pos: number, files: File[]) {
    if (!editor || !scope || !image) return;
    const top = topOf(editor.view, pos);
    const { good, refused: bad } = splitFiles(files, image.types);
    setRefused(bad.length > 0 ? { list: bad, top } : null);
    if (good.length === 0) return;
    const blocks = insertImages(editor, pos, good.map(() => null), defs);
    // Saved as they are if the editor goes away before the uploads end; the next load takes them out.
    markPending(blocks);
    const ids = good.map((file, i) => {
      const block = blocks[i]!;
      const [id] = uploadQueue().add(scope.site, [file], { onDone: (it) => fill(block, it, top) });
      return id!;
    });
    setPending((p) => ({ ...p, ...Object.fromEntries(blocks.map((b, i) => [b, ids[i]!])) }));
    setBatches((bs) => [...bs, { blocks, uploads: ids, top }]);
    onOpen(blocks);
  }

  // Remove on a failed upload's block: the block and the row go.
  const editorRef = useRef(editor);
  editorRef.current = editor;
  const removeBlock = useCallback((block: string, id: number) => {
    uploadQueue().dismiss(id);
    unmarkPending([block]);
    const ed = editorRef.current;
    if (!ed) return;
    const at = posOfId(ed.state.doc, block);
    if (at >= 0) ed.view.dispatch(ed.state.tr.delete(at, at + ed.state.doc.nodeAt(at)!.nodeSize));
  }, []);

  // Leaving with uploads still running: their empty blocks go from the draft, so the next save does not keep them
  // (the editor is still alive in this cleanup). The ids stay in the pending list for a save that never happens.
  const pendingRef = useRef(pending);
  pendingRef.current = pending;
  useEffect(() => {
    return () => {
      const ed = editorRef.current;
      if (!ed || ed.isDestroyed) return;
      const empty = Object.keys(pendingRef.current)
        .map((id) => posOfId(ed.state.doc, id))
        .filter((at) => at >= 0 && isEmptyImage(ed.state.doc.nodeAt(at)!))
        .sort((a, b) => b - a);
      if (empty.length === 0) return;
      let tr = ed.state.tr;
      for (const at of empty) tr = tr.delete(at, at + ed.state.doc.nodeAt(at)!.nodeSize);
      ed.view.dispatch(tr.setMeta("addToHistory", false));
    };
  }, []);

  // The upload of a block's empty media field, for PendingUploadContext. A new function only when the uploads
  // change: it is part of the canvas context, which must stay the same while typing.
  const pendingOf = useCallback(
    (block: string): { id: number; onRemove: () => void } | null => {
      const id = pending[block];
      return id === undefined ? null : { id, onRemove: () => removeBlock(block, id) };
    },
    [pending, removeBlock],
  );

  // Pictures the image block takes: drawer files of other kinds (a PDF) get no drop line.
  const takes = (dt: DataTransfer | null) => carriesFiles(dt) || (carriesMedia(dt) && draggedKinds(dt).some((k) => image?.types.includes(k as MediaKind) ?? false));

  const handleDOMEvents = {
    dragover: (view: EditorView, e: DragEvent) => {
      if (!can || (e.target instanceof Element && e.target.closest("[data-media-drop]"))) {
        setLine(null);
        return false;
      }
      if (!carriesMedia(e.dataTransfer) && !carriesFiles(e.dataTransfer)) return false;
      e.preventDefault();
      if (!takes(e.dataTransfer)) {
        if (e.dataTransfer) e.dataTransfer.dropEffect = "none";
        setLine(null);
        return true;
      }
      if (e.dataTransfer) e.dataTransfer.dropEffect = "copy";
      setLine(topOf(view, dropBoundary(view, e)));
      return true;
    },
    dragleave: (_view: EditorView, e: DragEvent) => {
      if (!(e.relatedTarget instanceof Node && e.currentTarget instanceof Node && e.currentTarget.contains(e.relatedTarget))) setLine(null);
      return false;
    },
    drop: (view: EditorView, e: DragEvent) => {
      setLine(null);
      // A media field inside a card takes its own drop.
      if (e.target instanceof Element && e.target.closest("[data-media-drop]")) return true;
      if (!can) return false;
      const dragged = readMediaDrag(e.dataTransfer);
      const files = Array.from(e.dataTransfer?.files ?? []);
      if (dragged.length === 0 && files.length === 0) return false;
      // Handled here, also when nothing fits: the drag's text must not land in the canvas.
      e.preventDefault();
      const pos = dropBoundary(view, e);
      if (dragged.length > 0) place(pos, dragged);
      else uploadAt(pos, files);
      return true;
    },
  };

  // Enter on drawer tiles: they go in after the block the caret is in.
  function insertAtCaret(files: DraggedMedia[]) {
    if (!can || !editor) return;
    const { doc } = editor.state;
    const index = Math.min(editor.state.selection.$from.index(0), doc.childCount - 1);
    place(posOf(doc, index) + doc.child(index).nodeSize, files.filter((f) => isPicture(f.kind)));
  }

  const overlay = (
    <>
      {line !== null && (
        <div className={styles.dropLine} style={{ top: line }} aria-hidden="true">
          <span>{t("media.drop.line")}</span>
        </div>
      )}
      {refused && (
        <div className={styles.dropRefused} style={{ top: refused.top }}>
          <Refusals list={refused.list} onClose={() => setRefused(null)} />
        </div>
      )}
      {ask && (
        <div className={styles.askGallery} style={{ top: ask.top }} role="group" aria-label={t("media.gallery.ask", { n: ask.ids.length })}>
          <span>{t("media.gallery.ask", { n: ask.ids.length })}</span>
          <Button size="sm" variant="ghost" onClick={() => setAsk(null)}>
            {t("media.gallery.keep")}
          </Button>
          <Button
            size="sm"
            variant="primary"
            onClick={() => {
              if (editor) mergeIntoGallery(editor, ask.ids, defs);
              setAsk(null);
            }}
          >
            {t("media.gallery.make")}
          </Button>
        </div>
      )}
    </>
  );

  return { handleDOMEvents, overlay, insertAtCaret, pendingOf };
}
