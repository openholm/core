import type { JSONContent } from "@tiptap/core";

export type Mark = "strong" | "em" | "code";
// A link to another document of the site: its content type and document id (shared by its locales).
export type DocRef = { type: string; doc: string };
// A link to a file of the site by its pid: it follows the file (a replace keeps the pid).
export type FileRef = { id: string };
// href, docref and mediaref are exclusive.
export type Span = { text: string; marks?: Mark[]; href?: string; docref?: DocRef; mediaref?: FileRef };

// Canonical order of marks in a span.
const MARK_ORDER: Mark[] = ["strong", "em", "code"];
// ProseMirror mark names of the TipTap extensions.
const NODE_MARK: Record<Mark, string> = { strong: "bold", em: "italic", code: "code" };
const SPAN_KEYS = new Set(["text", "marks", "href", "docref", "mediaref"]);
const LINK_KEYS = ["href", "docref", "mediaref"] as const;

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

// Same set as the server's safeHref (openholm.com/modules/blocks/inline.go): "/path", "https://…", "mailto:…".
export function validHref(href: string): boolean {
  if (href === "" || href.startsWith("//")) return false;
  for (const ch of href) {
    const code = ch.codePointAt(0) ?? 0;
    if (code <= 0x20 || code === 0x7f || ch === "\\") return false;
  }
  return href.startsWith("/") || href.startsWith("https://") || href.startsWith("mailto:");
}

function isDocRef(v: unknown): v is DocRef {
  return isObject(v) && Object.keys(v).length === 2 && typeof v["type"] === "string" && typeof v["doc"] === "string";
}

function isFileRef(v: unknown): v is FileRef {
  return isObject(v) && Object.keys(v).length === 1 && typeof v["id"] === "string";
}

// True when every span has exactly the shape the editor writes back, so editing it as text loses nothing.
export function isSpanList(v: unknown): v is Span[] {
  if (!Array.isArray(v)) return false;
  return v.every((s) => {
    if (!isObject(s) || typeof s["text"] !== "string") return false;
    if (Object.keys(s).some((k) => !SPAN_KEYS.has(k))) return false;
    const marks = s["marks"];
    if (marks !== undefined && !(Array.isArray(marks) && marks.every((m) => MARK_ORDER.includes(m as Mark)) && new Set(marks).size === marks.length)) return false;
    if (s["href"] !== undefined && (typeof s["href"] !== "string" || s["href"] === "")) return false;
    if (s["docref"] !== undefined && !isDocRef(s["docref"])) return false;
    if (s["mediaref"] !== undefined && !isFileRef(s["mediaref"])) return false;
    // One link target per span.
    return LINK_KEYS.filter((k) => s[k] !== undefined).length <= 1;
  });
}

// Text nodes of one text block.
export function spansToInline(spans: Span[]): JSONContent[] {
  const content: JSONContent[] = [];
  for (const span of spans) {
    if (span.text === "") continue; // ProseMirror has no empty text nodes
    const marks: NonNullable<JSONContent["marks"]> = MARK_ORDER.filter((m) => span.marks?.includes(m)).map((m) => ({ type: NODE_MARK[m] }));
    if (span.mediaref) marks.push({ type: "mediaref", attrs: { id: span.mediaref.id } });
    else if (span.docref) marks.push({ type: "docref", attrs: { type: span.docref.type, doc: span.docref.doc } });
    else if (span.href) marks.push({ type: "link", attrs: { href: span.href } });
    content.push(marks.length > 0 ? { type: "text", text: span.text, marks } : { type: "text", text: span.text });
  }
  return content;
}

export function spansToDoc(spans: Span[]): JSONContent {
  const content = spansToInline(spans);
  return { type: "doc", content: [content.length > 0 ? { type: "paragraph", content } : { type: "paragraph" }] };
}

function spanOfText(node: JSONContent): Span {
  const found = new Set<string>();
  let href: string | undefined;
  let docref: DocRef | undefined;
  let mediaref: FileRef | undefined;
  for (const m of node.marks ?? []) {
    if (m.type === "link") {
      const h = (m.attrs as { href?: unknown } | undefined)?.href;
      if (typeof h === "string" && h !== "") href = h;
    } else if (m.type === "docref") {
      const a = m.attrs as { type?: unknown; doc?: unknown } | undefined;
      if (typeof a?.type === "string" && typeof a.doc === "string") docref = { type: a.type, doc: a.doc };
    } else if (m.type === "mediaref") {
      const id = (m.attrs as { id?: unknown } | undefined)?.id;
      if (typeof id === "string" && id !== "") mediaref = { id };
    } else found.add(m.type);
  }
  const marks = MARK_ORDER.filter((m) => found.has(NODE_MARK[m]));
  const span: Span = { text: node.text ?? "" };
  if (marks.length > 0) span.marks = marks;
  if (mediaref !== undefined) span.mediaref = mediaref;
  else if (docref !== undefined) span.docref = docref;
  else if (href !== undefined) span.href = href;
  return span;
}

function sameStyle(a: Span, b: Span): boolean {
  return (
    a.href === b.href &&
    a.docref?.type === b.docref?.type &&
    a.docref?.doc === b.docref?.doc &&
    a.mediaref?.id === b.mediaref?.id &&
    (a.marks ?? []).join() === (b.marks ?? []).join()
  );
}

// Spans of one text block's inline content; adjacent runs with equal marks and link merge into one span.
export function inlineToSpans(content: JSONContent[] | undefined): Span[] {
  const out: Span[] = [];
  let last: Span | undefined;
  for (const node of content ?? []) {
    if (node.type !== "text" || !node.text) continue;
    const next = spanOfText(node);
    if (last && sameStyle(last, next)) last.text += next.text;
    else {
      out.push(next);
      last = next;
    }
  }
  return out;
}

export function docToSpans(doc: JSONContent): Span[] {
  return (doc.content ?? []).flatMap((block) => inlineToSpans(block.content));
}
