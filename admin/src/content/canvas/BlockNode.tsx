import type { NodeViewProps } from "@tiptap/react";
import { NodeViewContent, NodeViewWrapper, useEditorState } from "@tiptap/react";
import type { ReactNode } from "react";
import { createContext, useContext } from "react";
import { resolveSchema } from "../../forms/resolve";
import { hiddenNames } from "../../forms/visible";
import type { FieldErrors, Schema } from "../../forms/SchemaForm";
import { t } from "../../i18n/t";
import type { MenuItem } from "../../ui";
import { MediaLine, isMediaValue } from "../../media/MediaField";
import { BlockNameContext, PendingUploadContext } from "../../media/scope";
import { BlockCard } from "../BlockCard";
import type { BlockDef, UnavailableDef, UnsupportedDef } from "../draft";
import styles from "./canvas.module.css";
import { blockIcon } from "./blockIcons";
import { blockMenuItems } from "./blockMenu";
import { cardSummary } from "./cardSummary";
import { fieldRows } from "./fieldRows";
import { mediaSlot } from "./mediaDrop";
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
}

export const CanvasContext = createContext<CanvasCtx>({ defs: {}, unavailable: {}, unsupported: {}, errors: {}, readOnly: true, open: new Set(), toggle: () => {}, marked: null, pendingOf: () => null, rows: null, focus: null, focused: () => {} });

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

function propertiesOf(schema: unknown): Record<string, unknown> {
  const root = isObject(schema) ? resolveSchema(schema as Schema, schema as Schema) : null;
  return root && isObject(root["properties"]) ? root["properties"] : {};
}

// The closed card of a media block: "<file> · alt ✓" for one picture, "5 images · 1 without alt" for a gallery; null
// when the block holds no media.
export function mediaSummary(def: BlockDef, data: unknown): ReactNode {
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
  const count = t(items.length === 1 ? "media.gallery.countOne" : "media.gallery.count", { n: items.length });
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
function summaryOf(def: BlockDef, data: unknown): ReactNode {
  const media = mediaSummary(def, data);
  if (def.group === undefined || def.group === "media") return media ?? cardSummary(def.schema, data);
  return cardSummary(def.schema, data) || media || "";
}

// The card's ⋯ menu: the block menu's items; each finds the block's place when chosen, since a node view is not
// redrawn when blocks above it move.
function cardMenu(props: NodeViewProps, locked: boolean): MenuItem[] {
  const opts = { locked, otherTheme: false };
  return blockMenuItems(props.editor, indexOf(props), opts).map((item) => ({
    ...item,
    onSelect: () => blockMenuItems(props.editor, indexOf(props), opts).find((it) => it.id === item.id)?.onSelect(),
  }));
}

// A structured block inside the text, drawn by BlockCard: click or Enter opens its schema form.
export function CardView(props: NodeViewProps) {
  const ctx = useContext(CanvasContext);
  const { node, selected, updateAttributes } = props;
  const { id, type, data, raw } = node.attrs as { id: unknown; type: unknown; data: unknown; raw: unknown };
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
        <UnavailableBlock label={locked.label} note={locked.note} selected={selected} readOnly={ctx.readOnly} onDelete={() => removeNode(props)} />
      </NodeViewWrapper>
    );
  }
  const label = def?.label ?? (typeof type === "string" ? type : t("editor.block.unknown"));
  const expandable = def !== undefined && typeof id === "string" && Object.keys(propertiesOf(def.schema)).length > 0;
  return (
    <NodeViewWrapper as="section" aria-label={label} className={styles.cardWrap}>
      <BlockNameContext value={label}>
      <PendingUploadContext value={typeof id === "string" ? ctx.pendingOf(id) : null}>
      <BlockCard
        label={label}
        schema={def?.schema as Schema | undefined}
        data={data}
        icon={blockIcon(def?.icon)}
        summary={def ? summaryOf(def, data) : ""}
        open={expandable ? ctx.open.has(id as string) : undefined}
        onToggle={() => ctx.toggle(id as string)}
        errors={ctx.errors}
        pointer={`/blocks/${index}/data`}
        invalid={hasErrors(ctx.errors, index)}
        selected={selected}
        note={id === ctx.marked ? t("editor.selectedInPreview") : undefined}
        readOnly={ctx.readOnly}
        menu={ctx.readOnly ? undefined : cardMenu(props, def === undefined)}
        onChange={(v) => updateAttributes({ data: v })}
        focus={ctx.focus !== null && ctx.focus.id === id ? ctx.focus.field : undefined}
        onFocused={ctx.focused}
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
