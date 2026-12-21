import { Mark } from "@tiptap/core";
import Bold from "@tiptap/extension-bold";
import Code from "@tiptap/extension-code";
import Italic from "@tiptap/extension-italic";
import Link from "@tiptap/extension-link";
import { t } from "../../i18n/t";
import { validHref } from "./spans";

// The span model allows code together with strong, em and a link.
const StackableCode = Code.extend({ excludes: "code" });

// A span links to one of an address, a document or a file: setting one replaces the others.
const LINK_MARKS = "link docref mediaref";
const SpanLink = Link.extend({ excludes: LINK_MARKS }).configure({
  openOnClick: false,
  autolink: false,
  linkOnPaste: false,
  isAllowedUri: (url) => validHref(url),
});

// A link to another document of the site, stored as {type, doc} and resolved by the site when it renders.
export const DocRefMark = Mark.create({
  name: "docref",
  inclusive: false,
  excludes: LINK_MARKS,
  addAttributes() {
    return {
      type: { default: "", parseHTML: (el) => el.getAttribute("data-docref-type") ?? "", renderHTML: (a) => ({ "data-docref-type": a["type"] }) },
      doc: { default: "", parseHTML: (el) => el.getAttribute("data-docref-doc") ?? "", renderHTML: (a) => ({ "data-docref-doc": a["doc"] }) },
    };
  },
  parseHTML() {
    // A pasted link to a page needs both halves; one without them stays plain text.
    return [{ tag: "span[data-docref-doc]", getAttrs: (el) => (el.getAttribute("data-docref-doc") && el.getAttribute("data-docref-type") ? null : false) }];
  },
  renderHTML({ HTMLAttributes }) {
    return ["span", { ...HTMLAttributes, class: "openholm-docref", title: t("forms.inline.docref") }, 0];
  },
});

const PID = /^[0-9a-f]{12}$/;

// A link to a file of the site, stored as {id} (its pid) and resolved to the file's address by the site when it renders.
export const MediaRefMark = Mark.create({
  name: "mediaref",
  inclusive: false,
  excludes: LINK_MARKS,
  addAttributes() {
    return {
      id: { default: "", parseHTML: (el) => el.getAttribute("data-mediaref-id") ?? "", renderHTML: (a) => ({ "data-mediaref-id": a["id"] }) },
    };
  },
  parseHTML() {
    // A pasted link to a file needs a pid; anything else stays plain text.
    return [{ tag: "span[data-mediaref-id]", getAttrs: (el) => (PID.test(el.getAttribute("data-mediaref-id") ?? "") ? null : false) }];
  },
  renderHTML({ HTMLAttributes }) {
    return ["span", { ...HTMLAttributes, class: "openholm-mediaref", title: t("forms.inline.mediaref") }, 0];
  },
});

// Marks of the span model, shared by the inline field editor and the canvas.
export const inlineMarks = [Bold, Italic, StackableCode, SpanLink, DocRefMark, MediaRefMark];
