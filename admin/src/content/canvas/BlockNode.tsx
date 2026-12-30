import type { NodeViewProps } from "@tiptap/react";
import { NodeViewContent, NodeViewWrapper, useEditorState } from "@tiptap/react";
import type { ReactNode } from "react";
import { createContext, useContext } from "react";
import { resolveSchema } from "../../forms/resolve";
import { hiddenNames } from "../../forms/visible";
import type { FieldErrors, Schema } from "../../forms/SchemaForm";
import { t } from "../../i18n/t";
import type { MenuItem } from "../../ui";
import { LandingLine, MediaLine, isMediaValue } from "../../media/MediaField";
import { galleryCount } from "../../media/MediaGallery";
import { PhotoLandingContext } from "../../media/landing";
import { BlockNameContext, PendingUploadContext } from "../../media/scope";
import { BlockCard } from "../BlockCard";
import type { BlockDef, ThemeTexts, UnavailableDef, UnsupportedDef } from "../draft";
import { onlyInNote } from "../draft";
import type { CanvasGlobals } from "../globals";
import styles from "./canvas.module.css";
import { blockIcon } from "./blockIcons";
import { blockMenuItems } from "./blockMenu";
import { cardSummary } from "./cardSummary";
import { fieldRows } from "./fieldRows";
import { GlobalCard } from "./GlobalCard";
import { mediaSlot } from "./mediaDrop";
import { starterNodes } from "./Starters";
import { UnavailableBlock } from "./UnavailableBlock";

// What the node views need from the editor screen; they render inside the canvas, under this provider.
export interface CanvasCtx {
  defs: Record<string, BlockDef>;
  // Block types of the other compiled themes: their blocks show as a locked card that can only be deleted.
  unavailable: Record<string, UnavailableDef>;
  // Module block types the site's theme does not render: locked cards too, with their own note.
  unsupported: Record<string, UnsupportedDef>;
  errors: FieldErrors;
  readOnly: boolean;
  // The themes the site is prepared for, for the texts for single themes; empty: only stored ones get tabs.
  siteThemes: { id: string; name: string }[];
  // Ids of the cards shown expanded.
  open: ReadonlySet<string>;
  toggle: (id: string) => void;
  // Id of the block picked in the preview.
  marked: string | null;
  // The upload a drop started for a block (its media field shows it), or null.
  pendingOf: (id: string) => { id: number; onRemove: () => void } | null;
  // Edit mode: closed cards list their fields under them, `limit` items per list (0: all); null: no rows.
  rows: { limit: number } | null;
  // The field of a card to focus (a click in the preview), until the card has done it.
  focus: { id: string; field: string } | null;
  focused: () => void;
  // The site's global blocks, for the cards of references; undefined: none known.
  globals?: CanvasGlobals;
  // "Save as global block" for the block at index; undefined where it is not offered.
  saveGlobalAt: (index: number) => (() => void) | undefined;
  // A phone: cards have no menu and are never taken away; the open one's form is drawn into this element, the block's
  // own screen. Null: a desktop.
  phone: { host: HTMLElement | null } | null;
}

// Whether a card of this type has a form to open.
export function hasForm(def: BlockDef | undefined): boolean {
  return def !== undefined && def.kind !== "global" && Object.keys(propertiesOf(def.schema)).length > 0;
}

export const CanvasContext = createContext<CanvasCtx>({ defs: {}, unavailable: {}, unsupported: {}, errors: {}, readOnly: true, siteThemes: [], open: new Set(), toggle: () => {}, marked: null, pendingOf: () => null, rows: null, focus: null, focused: () => {}, saveGlobalAt: () => undefined, phone: null });

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function propertiesOf(schema: unknown): Record<string, unknown> {
  const root = isObject(schema) ? resolveSchema(schema as Schema, schema as Schema) : null;
  return root && isObject(root["properties"]) ? root["properties"] : {};
}

// The closed card of a media block: "<file> · alt ✓" for one picture, "5 images · 1 without alt" for a gallery; null
// when the block holds no media.
export function mediaSummary(def: BlockDef, data: unknown, phone = false): ReactNode {
  if (!isObject(data)) return null;
  const root = def.schema as Schema;
  const hidden = hiddenNames(root, resolveSchema(root, root) ?? {}, data);
  const one = mediaSlot(def, false);
  if (one && !hidden.has(one.name)) {
    const v = data[one.name];
    return isMediaValue(v) ? <MediaLine pid={v.id} alt={v.alt ?? ""} /> : null;
  }
  const list = mediaSlot(def, true);
  const items = list && !hidden.has(list.name) && Array.isArray(data[list.name]) ? (data[list.name] as unknown[]).filter(isMediaValue) : null;
  if (!items || items.length === 0) return null;
  const without = items.filter((v) => (v.alt ?? "").trim() === "").length;
  const count = galleryCount(items.length, phone);
  return without > 0 ? `${count} · ${t(without === 1 ? "media.gallery.withoutOne" : "media.gallery.without", { n: without })}` : count;
}

function indexOf(props: NodeViewProps): number {
  const pos = props.getPos();
  return typeof pos === "number" ? props.editor.state.doc.resolve(pos).index(0) : -1;
}

// Removes the node of a card; the document always keeps one block, so the last one gives way to an empty paragraph.
function removeNode({ editor, node, getPos }: NodeViewProps) {
  const at = getPos();
  if (typeof at !== "number") return;
  const { state, view } = editor;
  const end = at + node.nodeSize;
  const tr = state.doc.childCount === 1 ? state.tr.replaceWith(at, end, state.schema.nodes["paragraph"]!.create()) : state.tr.delete(at, end);
  view.dispatch(tr);
  view.focus();
}

function hasErrors(errors: FieldErrors, index: number): boolean {
  const at = `/blocks/${index}`;
  return Object.keys(errors).some((p) => p === at || p.startsWith(`${at}/`));
}

// The card's line: a media block (or a type that names no group, as before groups) leads with its file; any other
// block with a picture says its title and button first, the file only when it has nothing else.
export function summaryOf(def: BlockDef, data: unknown, phone: boolean): ReactNode {
  const media = mediaSummary(def, data, phone);
  if (def.group === undefined || def.group === "media") return media ?? cardSummary(def.schema, data);
  return cardSummary(def.schema, data) || media || "";
}

// The card's ⋯ menu: the block menu's items; each finds the block's place when chosen, since a node view is not
// redrawn when blocks above it move.
function cardMenu(props: NodeViewProps, locked: boolean, ctx: CanvasCtx): MenuItem[] {
  const opts = (index: number) => ({ locked, otherTheme: false, saveGlobal: ctx.saveGlobalAt(index) });
  return blockMenuItems(props.editor, indexOf(props), opts(indexOf(props))).map((item) => ({
    ...item,
    onSelect: () => blockMenuItems(props.editor, indexOf(props), opts(indexOf(props))).find((it) => it.id === item.id)?.onSelect(),
  }));
}

// Detach: the reference gives way to copies of blocks (fresh ids, types the site does not offer left out), one undo step.
function detach({ editor, node, getPos }: NodeViewProps, defs: Record<string, BlockDef>, blocks: unknown[]) {
  const at = getPos();
  if (typeof at !== "number") return;
  const nodes = starterNodes({ id: "", label: "", blocks }, defs).map((n) => editor.schema.nodeFromJSON(n));
  const { state, view } = editor;
  const end = at + node.nodeSize;
  const tr = nodes.length > 0 ? state.tr.replaceWith(at, end, nodes) : state.tr.replaceWith(at, end, state.schema.nodes["paragraph"]!.create());
  view.dispatch(tr.scrollIntoView());
  view.focus();
}

// Writes a card's texts for themes. None left is {}, not null: a block saved without the key keeps what the server has.
// So a card that had none gets {} outside the history first, and undo goes back to that.
function setThemes({ editor, node, getPos, updateAttributes }: NodeViewProps, themes: ThemeTexts | undefined) {
  const at = getPos();
  if (node.attrs["themes"] === null && typeof at === "number") editor.view.dispatch(editor.state.tr.setNodeAttribute(at, "themes", {}).setMeta("addToHistory", false));
  updateAttributes({ themes: themes ?? {} });
}

// A structured block inside the text, drawn by BlockCard: click or Enter opens its schema form.
export function CardView(props: NodeViewProps) {
  const ctx = useContext(CanvasContext);
  const landing = useContext(PhotoLandingContext);
  const { node, selected, updateAttributes } = props;
  const { id, type, data, raw, themes } = node.attrs as { id: unknown; type: unknown; data: unknown; raw: unknown; themes: ThemeTexts | null };
  const index = indexOf(props);
  // Redrawn when blocks move around it, so the ⋯ menu's Move up / Move down stay right.
  useEditorState({ editor: props.editor, selector: ({ editor }) => `${editor.state.doc.childCount}:${indexOf(props)}` });
  const def = raw === null && typeof type === "string" && Object.hasOwn(ctx.defs, type) ? ctx.defs[type] : undefined;
  const other = raw === null && !def && typeof type === "string" && Object.hasOwn(ctx.unavailable, type) ? ctx.unavailable[type] : undefined;
  const unsupported = raw === null && !def && !other && typeof type === "string" && Object.hasOwn(ctx.unsupported, type) ? ctx.unsupported[type] : undefined;
  const locked = other ? { label: other.label, note: t("editor.blockOtherTheme", { theme: other.themeName }) } : unsupported ? { label: unsupported.label, note: t("editor.blockUnsupported") } : undefined;
  if (locked) {
    return (
      <NodeViewWrapper as="section" aria-label={locked.label} className={styles.cardWrap}>
        <UnavailableBlock label={locked.label} note={locked.note} selected={selected} readOnly={ctx.readOnly || ctx.phone !== null} onDelete={() => removeNode(props)} />
      </NodeViewWrapper>
    );
  }
  if (def?.kind === "global") {
    const doc = typeof data === "object" && data !== null ? (data as { doc?: unknown }).doc : undefined;
    const g = typeof doc === "string" ? ctx.globals?.byDoc?.get(doc) : undefined;
    if (ctx.globals?.byDoc && !g) {
      return (
        <NodeViewWrapper as="section" aria-label={def.label} className={styles.cardWrap}>
          <UnavailableBlock label={def.label} note={t("editor.global.notFound")} selected={selected} readOnly={ctx.readOnly || ctx.phone !== null} onDelete={() => removeNode(props)} />
        </NodeViewWrapper>
      );
    }
    const edit = ctx.globals?.edit;
    return (
      <NodeViewWrapper as="section" aria-label={g?.title ?? def.label} className={styles.cardWrap}>
        <GlobalCard
          global={g}
          label={def.label}
          defs={ctx.defs}
          selected={selected}
          readOnly={ctx.readOnly}
          onlyIn={onlyInNote(def)}
          note={id === ctx.marked ? t("editor.selectedInPreview") : undefined}
          menu={ctx.readOnly || ctx.phone ? undefined : cardMenu(props, true, ctx)}
          onEdit={g && edit ? () => edit(g) : undefined}
          onDetach={g && !ctx.phone ? () => detach(props, ctx.defs, g.blocks) : undefined}
        />
      </NodeViewWrapper>
    );
  }
  const label = def?.label ?? (typeof type === "string" ? type : t("editor.block.unknown"));
  const uploading = landing && typeof id === "string" ? landing.uploadIn(id) : null;
  const expandable = def !== undefined && typeof id === "string" && hasForm(def);
  return (
    <NodeViewWrapper as="section" aria-label={label} className={styles.cardWrap}>
      <BlockNameContext value={label}>
      <PendingUploadContext value={typeof id === "string" ? ctx.pendingOf(id) : null}>
      <BlockCard
        label={label}
        schema={def?.schema as Schema | undefined}
        data={data}
        icon={blockIcon(def?.icon)}
        summary={uploading !== null ? <LandingLine id={uploading} /> : def ? summaryOf(def, data, ctx.phone !== null) : ""}
        open={expandable ? ctx.open.has(id as string) : undefined}
        onToggle={() => ctx.toggle(id as string)}
        errors={ctx.errors}
        pointer={`/blocks/${index}/data`}
        invalid={hasErrors(ctx.errors, index)}
        selected={selected}
        onlyIn={onlyInNote(def)}
        note={id === ctx.marked ? t("editor.selectedInPreview") : undefined}
        readOnly={ctx.readOnly}
        menu={ctx.readOnly || ctx.phone ? undefined : cardMenu(props, def === undefined, ctx)}
        onChange={(v) => updateAttributes({ data: v })}
        themes={themes ?? undefined}
        siteThemes={ctx.siteThemes}
        unusedBy={def?.unusedBy}
        onThemes={def && !def.themeOwn ? (next) => setThemes(props, next) : undefined}
        focus={ctx.focus !== null && ctx.focus.id === id ? ctx.focus.field : undefined}
        onFocused={ctx.focused}
        host={ctx.phone ? ctx.phone.host : undefined}
        rows={ctx.rows && def && expandable ? fieldRows(def.schema, data, ctx.rows.limit) : undefined}
      />
      </PendingUploadContext>
      </BlockNameContext>
    </NodeViewWrapper>
  );
}

// A small text field beside a text block, for one optional string attribute; empty means absent.
function SideField({ label, value, readOnly, onChange }: { label: string; value: unknown; readOnly: boolean; onChange: (v: string | null) => void }) {
  return (
    <div contentEditable={false} className={styles.side}>
      <input
        type="text"
        aria-label={label}
        placeholder={label}
        className={styles.sideInput}
        value={typeof value === "string" ? value : ""}
        disabled={readOnly}
        onChange={(e) => onChange(e.target.value === "" ? null : e.target.value)}
      />
    </div>
  );
}

export function QuoteView({ node, updateAttributes }: NodeViewProps) {
  const ctx = useContext(CanvasContext);
  return (
    <NodeViewWrapper className={styles.quote}>
      <NodeViewContent<"blockquote"> as="blockquote" className={styles.quoteText} />
      <SideField label={t("editor.quote.attribution")} value={node.attrs["attribution"]} readOnly={ctx.readOnly} onChange={(v) => updateAttributes({ attribution: v })} />
    </NodeViewWrapper>
  );
}

export function CodeView({ node, updateAttributes }: NodeViewProps) {
  const ctx = useContext(CanvasContext);
  return (
    <NodeViewWrapper className={styles.code}>
      <SideField label={t("editor.code.language")} value={node.attrs["language"]} readOnly={ctx.readOnly} onChange={(v) => updateAttributes({ language: v })} />
      <pre className={styles.codeText}>
        <NodeViewContent<"code"> as="code" />
      </pre>
    </NodeViewWrapper>
  );
}
