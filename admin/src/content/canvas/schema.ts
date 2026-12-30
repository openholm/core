import type { AnyExtension, Attribute, Editor } from "@tiptap/core";
import { Extension, InputRule, Node, textblockTypeInputRule } from "@tiptap/core";
import Document from "@tiptap/extension-document";
import Paragraph from "@tiptap/extension-paragraph";
import Text from "@tiptap/extension-text";
import { Dropcursor, Gapcursor, UndoRedo } from "@tiptap/extensions";
import type { Node as PMNode } from "@tiptap/pm/model";
import { Fragment } from "@tiptap/pm/model";
import { NodeSelection, Plugin, PluginKey, TextSelection } from "@tiptap/pm/state";
import { Mapping } from "@tiptap/pm/transform";
import { Decoration, DecorationSet } from "@tiptap/pm/view";
import { ReactNodeViewRenderer } from "@tiptap/react";
import { inlineMarks } from "../../forms/inline/marks";
import type { BlockDef } from "../draft";
import { isThemeTexts } from "../draft";
import { CardView, CodeView, QuoteView } from "./BlockNode";
import type { ListStyle } from "./convert";
import { headingLevels, LIST_NODE, newBlockId, textKindOf } from "./convert";
import { keepCards } from "./keepCards";

// Every top-level node is one block: it keeps the block's id (shown as data-block-id, so the preview bridge and
// paste find it) and anchor (never copied: an anchor names one place on the page).
function blockAttrs(): Record<string, Attribute> {
  return {
    id: {
      default: null,
      keepOnSplit: false,
      parseHTML: (el) => el.getAttribute("data-block-id"),
      renderHTML: (a) => (typeof a["id"] === "string" ? { "data-block-id": a["id"] } : {}),
    },
    anchor: { default: null, keepOnSplit: false, rendered: false, parseHTML: () => null },
    // The block's texts for single themes (ThemeTexts); only a card's travel through a copy.
    themes: { default: null, keepOnSplit: false, rendered: false, parseHTML: () => null },
  };
}

const CanvasDocument = Document.extend({ content: "block+" });

const CanvasParagraph = Paragraph.extend({
  addAttributes() {
    return blockAttrs();
  },
});

const Heading = Node.create<{ levels: number[] }>({
  name: "heading",
  group: "block",
  content: "inline*",
  defining: true,
  addOptions() {
    return { levels: [2, 3, 4] };
  },
  addAttributes() {
    return { ...blockAttrs(), level: { default: this.options.levels[0], rendered: false, parseHTML: () => null } };
  },
  parseHTML() {
    const { levels } = this.options;
    // h1..h6 from a paste land on the nearest level the schema allows.
    return [1, 2, 3, 4, 5, 6].map((n) => ({ tag: `h${n}`, attrs: { level: levels.find((l) => l >= n) ?? levels[levels.length - 1] } }));
  },
  renderHTML({ node, HTMLAttributes }) {
    return [`h${node.attrs["level"] as number}`, HTMLAttributes, 0];
  },
  addInputRules() {
    // "# " is the largest level the schema allows, "## " the next one, and so on.
    return this.options.levels.map((level, i) =>
      textblockTypeInputRule({ find: new RegExp(`^(#{${i + 1}})\\s$`), type: this.type, getAttributes: { level } }),
    );
  },
  addKeyboardShortcuts() {
    return Object.fromEntries(this.options.levels.map((level) => [`Mod-Alt-${level}`, () => this.editor.commands.setNode(this.name, { level })]));
  },
});

const BLOCK_CHILD = /^(P|DIV|H[1-6]|UL|OL|PRE|BLOCKQUOTE|TABLE)$/;

// A quote is one line of spans plus an optional attribution (edited in the node view).
const Quote = Node.create({
  name: "quote",
  group: "block",
  content: "inline*",
  defining: true,
  addAttributes() {
    return {
      ...blockAttrs(),
      attribution: {
        default: null,
        parseHTML: (el) => el.getAttribute("data-attribution"),
        renderHTML: (a) => (typeof a["attribution"] === "string" ? { "data-attribution": a["attribution"] } : {}),
      },
    };
  },
  parseHTML() {
    return [
      // A quote of paragraphs becomes one quote per paragraph.
      { tag: "blockquote p", priority: 60 },
      { tag: "blockquote", getAttrs: (el) => (Array.from(el.children).some((c) => BLOCK_CHILD.test(c.tagName)) ? false : null) },
    ];
  },
  renderHTML({ HTMLAttributes }) {
    return ["blockquote", HTMLAttributes, 0];
  },
  addInputRules() {
    return [textblockTypeInputRule({ find: /^>\s$/, type: this.type })];
  },
  addNodeView() {
    return ReactNodeViewRenderer(QuoteView);
  },
});

const CodeBlock = Node.create({
  name: "codeBlock",
  // Above the core keymap (Enter), below the paragraph (the default block).
  priority: 900,
  group: "block",
  content: "text*",
  marks: "",
  code: true,
  defining: true,
  addAttributes() {
    return {
      ...blockAttrs(),
      language: {
        default: null,
        parseHTML: (el) => el.getAttribute("data-language") ?? /language-([\w+#-]{1,40})/.exec(el.querySelector("code")?.className ?? "")?.[1] ?? null,
        renderHTML: (a) => (typeof a["language"] === "string" ? { "data-language": a["language"] } : {}),
      },
    };
  },
  parseHTML() {
    return [{ tag: "pre", preserveWhitespace: "full" }];
  },
  renderHTML({ HTMLAttributes }) {
    return ["pre", HTMLAttributes, ["code", 0]];
  },
  addInputRules() {
    return [
      textblockTypeInputRule({
        find: /^```([\w+#-]{1,40})?\s$/,
        type: this.type,
        getAttributes: (m) => ({ language: m[1] ?? null }),
      }),
    ];
  },
  addKeyboardShortcuts() {
    return {
      "Mod-Enter": () => this.editor.isActive(this.name) && this.editor.commands.exitCode(),
      // Enter on a second empty line at the end leaves the code block.
      Enter: ({ editor }) => {
        const { $from, empty } = editor.state.selection;
        if (!empty || $from.parent.type !== this.type || $from.parentOffset !== $from.parent.content.size) return false;
        if (!$from.parent.textContent.endsWith("\n\n")) return false;
        return editor.chain().command(({ tr }) => {
          tr.delete($from.pos - 2, $from.pos);
          return true;
        }).exitCode().run();
      },
    };
  },
  addNodeView() {
    return ReactNodeViewRenderer(CodeView);
  },
});

// ---- Lists ----
// A list is one block of one level: its items hold inline text only (the block's schema has no way to nest), so
// there is no node for an item's own paragraph and Tab does nothing in a list.

// The Markdown marker at the start of a paragraph ("- ", "* ", "1. ") turns that paragraph into a list; its text
// becomes the first item and the block keeps its id and anchor.
function listRule(find: RegExp, style: ListStyle, attrsOf: (m: RegExpMatchArray) => Record<string, unknown>): InputRule {
  return new InputRule({
    find,
    handler: ({ state, range, match }) => {
      const $from = state.doc.resolve(range.from);
      if ($from.depth !== 1 || $from.parent.type.name !== "paragraph" || $from.parentOffset !== 0) return null;
      const { schema, tr } = state;
      const { id, anchor } = $from.parent.attrs;
      const text = $from.parent.content.cut(range.to - $from.start());
      const item = schema.nodes["listItem"]!.create(null, text);
      const start = $from.before(1);
      tr.replaceWith(start, $from.after(1), schema.nodes[LIST_NODE[style]]!.create({ id, anchor, ...attrsOf(match) }, item));
      tr.setSelection(TextSelection.create(tr.doc, start + 2));
      return undefined;
    },
  });
}

const BulletList = Node.create({
  name: "bulletList",
  group: "block",
  content: "listItem+",
  addAttributes() {
    return blockAttrs();
  },
  parseHTML() {
    return [{ tag: "ul" }];
  },
  renderHTML({ HTMLAttributes }) {
    return ["ul", HTMLAttributes, 0];
  },
  addInputRules() {
    return [listRule(/^[-*]\s$/, "bullet", () => ({}))];
  },
});

const OrderedList = Node.create({
  name: "orderedList",
  group: "block",
  content: "listItem+",
  addAttributes() {
    return {
      ...blockAttrs(),
      // The number of the first item; none (the usual 1) is not written to the block.
      start: {
        default: null,
        parseHTML: (el) => {
          const n = Number(el.getAttribute("start"));
          return Number.isInteger(n) && n >= 1 ? n : null;
        },
        renderHTML: (a) => (typeof a["start"] === "number" ? { start: a["start"] } : {}),
      },
    };
  },
  parseHTML() {
    return [{ tag: "ol" }];
  },
  renderHTML({ HTMLAttributes }) {
    return ["ol", HTMLAttributes, 0];
  },
  addInputRules() {
    // "1. " starts a list at one (no start is kept), "3. " at three.
    return [listRule(/^([1-9]\d{0,5})\.\s$/, "number", (m) => ({ start: Number(m[1]) === 1 ? null : Number(m[1]) }))];
  },
});

// Takes the item the caret is in out of its list as a paragraph between the items before it and those after it. The
// part of the list that comes first keeps the block's id and anchor; a part that follows keeps counting from where the
// numbers were. An item that was the whole list turns the block into the paragraph.
function liftItem(editor: Editor): boolean {
  const { state, view } = editor;
  const { $from } = state.selection;
  if ($from.depth !== 2 || $from.parent.type.name !== "listItem") return false;
  const list = $from.node(1);
  const index = $from.index(1);
  const before = list.content.cut(0, $from.before(2) - $from.start(1));
  const after = list.content.cut($from.after(2) - $from.start(1));
  const { schema } = state;
  const parts: PMNode[] = [];
  if (before.size > 0) parts.push(list.type.create(list.attrs, before));
  const carried = before.size === 0 && after.size === 0;
  const paragraph = schema.nodes["paragraph"]!.create(carried ? { id: list.attrs["id"], anchor: list.attrs["anchor"], themes: list.attrs["themes"] } : null, $from.parent.content);
  const caret = parts.reduce((n, p) => n + p.nodeSize, 0) + 1;
  parts.push(paragraph);
  if (after.size > 0) {
    const attrs: Record<string, unknown> = before.size > 0 ? { id: null, anchor: null } : list.attrs;
    // Counting on only matters to a numbered list; a bulleted one has no start to set.
    if (list.type.name === "orderedList" && before.size > 0) attrs["start"] = ((list.attrs["start"] as number | null) ?? 1) + index + 1;
    parts.push(list.type.create(attrs, after));
  }
  const at = $from.before(1);
  const tr = state.tr.replaceWith(at, $from.after(1), Fragment.from(parts));
  view.dispatch(tr.setSelection(TextSelection.create(tr.doc, at + caret)).scrollIntoView());
  return true;
}

// Pasted lists as an item holds them: pages and word processors wrap an item's text in <p> and nest lists, but an item
// is inline text only. The text of a <p> joins its item (a space between several) and the items of a nested list
// follow their parent item in the same list.
function flatListHTML(html: string): string {
  const doc = new DOMParser().parseFromString(html, "text/html");
  for (const p of doc.querySelectorAll("li > p")) p.replaceWith(...p.childNodes, ...(p.nextElementSibling ? [" "] : []));
  for (const list of doc.querySelectorAll("li ul, li ol")) {
    const parent = list.closest("li");
    parent?.after(...list.querySelectorAll(":scope > li"));
    list.remove();
  }
  return doc.body.innerHTML;
}

// Enter on an empty item and Backspace at the start of the first one leave the list; elsewhere ProseMirror's own
// splitting and joining of items serve.
const ListItem = Node.create({
  name: "listItem",
  // Above the core keymap (Enter, Backspace), below the paragraph (the default block).
  priority: 900,
  content: "inline*",
  defining: true,
  parseHTML() {
    return [{ tag: "li" }];
  },
  renderHTML({ HTMLAttributes }) {
    return ["li", HTMLAttributes, 0];
  },
  addProseMirrorPlugins() {
    return [new Plugin({ key: new PluginKey("flatLists"), props: { transformPastedHTML: flatListHTML } })];
  },
  addKeyboardShortcuts() {
    return {
      Enter: ({ editor }) => {
        const { $from, empty } = editor.state.selection;
        return empty && $from.parent.type === this.type && $from.parent.content.size === 0 && liftItem(editor);
      },
      Backspace: ({ editor }) => {
        const { $from, empty } = editor.state.selection;
        return empty && $from.parent.type === this.type && $from.parentOffset === 0 && $from.index(1) === 0 && liftItem(editor);
      },
    };
  },
});

// Switches the list the selection is in between bullets and numbers; false when it is in no list. A start belongs to
// the numbered list only, so it goes when the list turns into bullets.
export function setListStyle(editor: Editor, style: ListStyle): boolean {
  const { state, view } = editor;
  const { $from } = state.selection;
  const list = $from.depth >= 1 ? $from.node(1) : null;
  const type = state.schema.nodes[LIST_NODE[style]];
  if (!list || !type || !Object.values(LIST_NODE).includes(list.type.name)) return false;
  if (list.type !== type) view.dispatch(state.tr.setNodeMarkup($from.before(1), type, { id: list.attrs["id"], anchor: list.attrs["anchor"] }));
  view.focus();
  return true;
}

// Any other block: an atom drawn as a card. `raw` keeps a block that is off the stored shape, whole.
const OpenholmBlock = Node.create<{ onOpen: (id: string) => void; types: ReadonlySet<string> }>({
  name: "openholmBlock",
  priority: 900,
  group: "block",
  atom: true,
  selectable: true,
  addOptions() {
    return { onOpen: () => {}, types: new Set<string>() };
  },
  addAttributes() {
    const hidden = { default: null, rendered: false, parseHTML: () => null };
    return { ...blockAttrs(), type: hidden, data: hidden, raw: hidden };
  },
  parseHTML() {
    return [
      {
        tag: "div[data-openholm-block]",
        // A pasted card is taken only for a block type of this build, and never as a raw block (raw keeps a stored
        // block whole; a paste of one becomes an editable card and its form shows what is wrong).
        getAttrs: (el) => {
          try {
            const v = JSON.parse(el.getAttribute("data-openholm-block") ?? "") as Record<string, unknown>;
            const type = v["type"];
            if (typeof type !== "string" || !this.options.types.has(type)) return false;
            return { type, data: v["data"] ?? null, themes: isThemeTexts(v["themes"]) ? v["themes"] : null, raw: null };
          } catch {
            return false;
          }
        },
      },
    ];
  },
  renderHTML({ node, HTMLAttributes }) {
    const { type, data, themes, raw } = node.attrs;
    return ["div", { ...HTMLAttributes, "data-openholm-block": JSON.stringify({ type, data, themes: themes ?? undefined, raw }) }];
  },
  addKeyboardShortcuts() {
    return {
      Enter: ({ editor }) => {
        const sel = editor.state.selection;
        if (!(sel instanceof NodeSelection) || sel.node.type !== this.type || typeof sel.node.attrs["id"] !== "string") return false;
        this.options.onOpen(sel.node.attrs["id"]);
        return true;
      },
    };
  },
  addNodeView() {
    return ReactNodeViewRenderer(CardView, { trackNodeViewPosition: true });
  },
});

// Positions of the top-level nodes that must give up their value of `attr` (an id or an anchor) because another
// node has the same one. The keeper is the node that had it before the change, except that a split which left
// that node empty (Enter at the start of a block) passes it to the part holding the text.
function duplicates(attr: "id" | "anchor", oldDoc: PMNode, doc: PMNode, mapping: Mapping): number[] {
  const before = new Map<string, number>();
  oldDoc.forEach((node, pos) => {
    const v = node.attrs[attr];
    if (typeof v === "string") before.set(v, mapping.map(pos, 1));
  });
  const groups = new Map<string, number[]>();
  doc.forEach((node, pos) => {
    const v = node.attrs[attr];
    if (typeof v === "string") groups.set(v, [...(groups.get(v) ?? []), pos]);
  });
  const out: number[] = [];
  for (const [v, positions] of groups) {
    if (positions.length < 2) continue;
    const mapped = before.get(v);
    let keep = positions.find((p) => p === mapped) ?? positions[0]!;
    const kept = doc.nodeAt(keep);
    if (kept?.isTextblock && kept.content.size === 0) {
      keep = positions.find((p) => (doc.nodeAt(p)?.content.size ?? 0) > 0) ?? keep;
    }
    out.push(...positions.filter((p) => p !== keep));
  }
  return out;
}

const isRaw = (node: PMNode) => node.attrs["raw"] !== undefined && node.attrs["raw"] !== null;

// Gives every top-level node a unique id and keeps anchors unique. New nodes get an id; of two nodes with the
// same id or anchor (a split — ProseMirror copies all attributes unless the caret is at the end —, a paste of a
// copy, a duplicate), one keeps it (see duplicates) and the other gets a fresh id and no anchor.
const BlockIds = Extension.create({
  name: "blockIds",
  addProseMirrorPlugins() {
    return [
      new Plugin({
        key: new PluginKey("blockIds"),
        appendTransaction(trs, oldState, state) {
          if (!trs.some((tr) => tr.docChanged)) return null;
          const mapping = new Mapping();
          for (const tr of trs) mapping.appendMapping(tr.mapping);
          const tr = state.tr;
          const freshIds = new Set(duplicates("id", oldState.doc, state.doc, mapping));
          state.doc.forEach((node, pos) => {
            if (!isRaw(node) && (typeof node.attrs["id"] !== "string" || freshIds.has(pos))) tr.setNodeAttribute(pos, "id", newBlockId());
          });
          // A split copies the texts for themes to both parts: the one with the new id gives them up. A card is never
          // split, so a pasted or duplicated one keeps its own.
          state.doc.forEach((node, pos) => {
            if (freshIds.has(pos) && node.type.name !== "openholmBlock" && node.attrs["themes"] !== null) tr.setNodeAttribute(pos, "themes", null);
          });
          for (const pos of duplicates("anchor", oldState.doc, state.doc, mapping)) tr.setNodeAttribute(pos, "anchor", null);
          return tr.docChanged ? tr : null;
        },
      }),
    ];
  },
});

// Indexes of the top-level blocks with errors, set by the editor screen through this key's meta.
export const invalidBlocksKey = new PluginKey<ReadonlySet<number>>("invalidBlocks");

// Marks blocks with errors (text blocks have no field of their own to show them).
const InvalidBlocks = Extension.create({
  name: "invalidBlocks",
  addProseMirrorPlugins() {
    return [
      new Plugin<ReadonlySet<number>>({
        key: invalidBlocksKey,
        state: {
          init: () => new Set(),
          apply: (tr, value) => (tr.getMeta(invalidBlocksKey) as ReadonlySet<number> | undefined) ?? value,
        },
        props: {
          decorations(state) {
            const bad = invalidBlocksKey.getState(state);
            if (!bad || bad.size === 0) return null;
            const out: Decoration[] = [];
            state.doc.forEach((node, pos, i) => {
              if (bad.has(i)) out.push(Decoration.node(pos, pos + node.nodeSize, { class: "openholm-invalid" }));
            });
            return DecorationSet.create(state.doc, out);
          },
        },
      }),
    ];
  },
});

// Id of the block picked in the preview, set by the canvas through this key's meta.
export const markedBlockKey = new PluginKey<string | null>("markedBlock");

// Rings the block picked in the preview (Split).
const MarkedBlock = Extension.create({
  name: "markedBlock",
  addProseMirrorPlugins() {
    return [
      new Plugin<string | null>({
        key: markedBlockKey,
        state: {
          init: () => null,
          apply: (tr, value) => {
            const next = tr.getMeta(markedBlockKey) as string | null | undefined;
            return next === undefined ? value : next;
          },
        },
        props: {
          decorations(state) {
            const id = markedBlockKey.getState(state);
            if (!id) return null;
            let out: Decoration | null = null;
            state.doc.forEach((node, pos) => {
              if (!out && node.attrs["id"] === id) out = Decoration.node(pos, pos + node.nodeSize, { class: "openholm-marked" });
            });
            return out ? DecorationSet.create(state.doc, [out]) : null;
          },
        },
      }),
    ];
  },
});

export interface CanvasConfig {
  defs: Record<string, BlockDef>;
  // Opens (or closes) the card of a block, from Enter on a selected card.
  onOpenCard: (id: string) => void;
  // True while no edit of the text may remove a card (a phone).
  keepCards?: () => boolean;
}

// The canvas schema: only these nodes and marks exist, so a paste keeps text, headings and marks and
// drops everything else.
export function canvasExtensions({ defs, onOpenCard, keepCards: keep }: CanvasConfig): AnyExtension[] {
  const has = (type: string) => textKindOf(type, defs) !== undefined;
  const levels = headingLevels(defs["heading"]);
  const out: AnyExtension[] = [CanvasDocument, CanvasParagraph, Text, ...inlineMarks];
  if (has("heading")) out.push(Heading.configure({ levels }));
  if (has("quote")) out.push(Quote);
  if (has("code")) out.push(CodeBlock);
  if (has("list")) out.push(BulletList, OrderedList, ListItem);
  out.push(OpenholmBlock.configure({ onOpen: onOpenCard, types: new Set(Object.keys(defs)) }), BlockIds, InvalidBlocks, MarkedBlock, UndoRedo, Dropcursor, Gapcursor);
  if (keep) out.push(keepCards(keep));
  return out;
}
