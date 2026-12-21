import type { Editor } from "@tiptap/core";
import { useEditorState } from "@tiptap/react";
import { Bold, Code, FileSymlink, Italic, Link, List, ListOrdered, Paperclip } from "lucide-react";
import type { ReactNode } from "react";
import { useLayoutEffect, useRef, useState } from "react";
import { t } from "../../i18n/t";
import { IconButton } from "../../ui";
import styles from "./canvas.module.css";
import { clampLeft } from "./place";
import { setListStyle } from "./schema";

export interface ToolbarProps {
  editor: Editor;
  // Offset inside the canvas (place.ts toolbarTop); left is kept inside the canvas width `bound`.
  top: number;
  left: number;
  bound: number;
  onLink: () => void;
  onDocref: () => void;
  onFile: () => void;
}

// Floating toolbar over a text selection: B / I / code / link / link to a page / link to a file; in a list also
// bullets / numbers, which switch the whole list.
export function Toolbar({ editor, top, left, bound, onLink, onDocref, onFile }: ToolbarProps) {
  const bar = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  useLayoutEffect(() => setWidth(bar.current?.offsetWidth ?? 0), []);
  const state = useEditorState({
    editor,
    selector: ({ editor: e }) => ({
      strong: e.isActive("bold"),
      em: e.isActive("italic"),
      code: e.isActive("code"),
      link: e.isActive("link"),
      docref: e.isActive("docref"),
      mediaref: e.isActive("mediaref"),
      list: e.isActive("bulletList") ? "bullet" : e.isActive("orderedList") ? "number" : null,
    }),
  });
  const toggle = (cmd: "toggleBold" | "toggleItalic" | "toggleCode") => () => {
    editor.chain().focus()[cmd]().run();
  };
  const button = (label: string, icon: ReactNode, on: boolean, onClick: () => void) => (
    <IconButton label={label} icon={icon} className={styles.tool} aria-pressed={on} onClick={onClick} />
  );
  return (
    <div
      ref={bar}
      role="toolbar"
      aria-label={t("forms.inline.toolbar")}
      className={styles.toolbar}
      style={{ top, left: clampLeft(left, width, bound) }}
      // Keep the selection in the canvas while a button is pressed.
      onMouseDown={(e) => e.preventDefault()}
    >
      {button(t("forms.inline.bold"), <Bold size={16} />, state.strong, toggle("toggleBold"))}
      {button(t("forms.inline.italic"), <Italic size={16} />, state.em, toggle("toggleItalic"))}
      {button(t("forms.inline.code"), <Code size={16} />, state.code, toggle("toggleCode"))}
      {button(t("forms.inline.link"), <Link size={16} />, state.link, onLink)}
      {button(t("forms.inline.docref"), <FileSymlink size={16} />, state.docref, onDocref)}
      {button(t("forms.inline.mediaref"), <Paperclip size={16} />, state.mediaref, onFile)}
      {state.list !== null && button(t("editor.list.bullet"), <List size={16} />, state.list === "bullet", () => setListStyle(editor, "bullet"))}
      {state.list !== null && button(t("editor.list.number"), <ListOrdered size={16} />, state.list === "number", () => setListStyle(editor, "number"))}
    </div>
  );
}
