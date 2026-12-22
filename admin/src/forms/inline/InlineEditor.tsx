import type { Editor } from "@tiptap/core";
import { Extension } from "@tiptap/core";
import Document from "@tiptap/extension-document";
import Paragraph from "@tiptap/extension-paragraph";
import Text from "@tiptap/extension-text";
import { UndoRedo } from "@tiptap/extensions";
import type { Node as PMNode } from "@tiptap/pm/model";
import { Fragment, Slice } from "@tiptap/pm/model";
import { EditorContent, useEditor, useEditorState } from "@tiptap/react";
import { Bold as BoldIcon, Code as CodeIcon, Italic as ItalicIcon, Link as LinkIcon } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { t } from "../../i18n/t";
import type { FieldControlProps } from "../../ui";
import { Button, Field, IconButton, Modal, TextField } from "../../ui";
import styles from "./InlineEditor.module.css";
import { inlineMarks } from "./marks";
import type { Span } from "./spans";
import { docToSpans, spansToDoc, validHref } from "./spans";

// One block holds one span list, so the document is exactly one paragraph.
const SingleDocument = Document.extend({ content: "paragraph" });

// Enter would try to split the paragraph; swallow it (and the Shift/Mod variants).
const OneLine = Extension.create({
  name: "oneLine",
  priority: 1000,
  addKeyboardShortcuts() {
    return { Enter: () => true, "Shift-Enter": () => true, "Mod-Enter": () => true };
  },
});

const extensions = [SingleDocument, Paragraph, Text, ...inlineMarks, UndoRedo, OneLine];

// Pasted blocks are folded into one line: their inline content joined by spaces.
export function foldPasted(slice: Slice): Slice {
  const inline: PMNode[] = [];
  let first = true;
  slice.content.descendants((node) => {
    if (node.isInline) {
      inline.push(node);
      return false;
    }
    if (node.isTextblock) {
      if (!first) {
        const space = node.type.schema.text(" ");
        inline.push(space);
      }
      first = false;
    }
    return true;
  });
  return new Slice(Fragment.from(inline), 0, 0);
}

export interface InlineEditorProps {
  label: string;
  value: Span[];
  onChange: (spans: Span[]) => void;
  hint?: string;
  error?: string;
  required?: boolean;
  readOnly?: boolean;
  // Its place in the data (data-pointer), by which a jump finds it.
  pointer?: string;
}

function normalized(spans: Span[]): string {
  return JSON.stringify(docToSpans(spansToDoc(spans)));
}

export function InlineEditor({ label, value, onChange, hint, error, required, readOnly = false, pointer }: InlineEditorProps) {
  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;
  // The last span list that either side agreed on; stops echoes from resetting the editor.
  const last = useRef(normalized(value));
  const [linkOpen, setLinkOpen] = useState(false);
  // Read when the dialog opens: the editor does not re-render on selection changes.
  const [linkHref, setLinkHref] = useState<string>();

  const editor = useEditor({
    extensions,
    content: spansToDoc(value),
    editable: !readOnly,
    editorProps: { transformPasted: (slice) => foldPasted(slice) },
    onUpdate: ({ editor: e }) => {
      const spans = docToSpans(e.getJSON());
      last.current = JSON.stringify(spans);
      onChangeRef.current(spans);
    },
  });

  useEffect(() => {
    if (!editor) return;
    const incoming = normalized(value);
    if (incoming !== last.current) {
      last.current = incoming;
      editor.commands.setContent(spansToDoc(value), { emitUpdate: false });
    }
  }, [editor, value]);

  useEffect(() => {
    editor?.setEditable(!readOnly, false);
  }, [editor, readOnly]);

  return (
    <Field label={label} hint={hint} error={error} required={required}>
      {(control) => (
        <div className={`${styles.box} ${error ? styles.invalid : ""}`}>
          {editor && <Toolbar editor={editor} disabled={readOnly} onLink={() => {
                setLinkHref(editor.getAttributes("link")["href"] as string | undefined);
                setLinkOpen(true);
              }} />}
          {editor && <Surface editor={editor} label={label} control={control} pointer={pointer} />}
          {editor && (
            <LinkDialog
              open={linkOpen}
              initial={linkHref}
              onClose={() => setLinkOpen(false)}
              onApply={(href) => {
                editor.chain().focus().extendMarkRange("link").setLink({ href }).run();
                setLinkOpen(false);
              }}
              onRemove={() => {
                editor.chain().focus().extendMarkRange("link").unsetLink().run();
                setLinkOpen(false);
              }}
            />
          )}
        </div>
      )}
    </Field>
  );
}

// Wires the Field's id and aria attributes onto the contenteditable element.
function Surface({ editor, label, control, pointer }: { editor: Editor; label: string; control: FieldControlProps; pointer: string | undefined }) {
  const { id, "aria-describedby": describedBy, "aria-invalid": invalid, "aria-required": required } = control;
  useEffect(() => {
    // Set on the DOM node: ProseMirror only manages the attributes it was given at creation.
    const dom = editor.view.dom;
    const attributes: Record<string, string | undefined> = {
      id,
      "aria-label": label,
      "aria-multiline": "false",
      "aria-describedby": describedBy,
      "aria-invalid": invalid ? "true" : undefined,
      "aria-required": required ? "true" : undefined,
      "data-pointer": pointer,
    };
    for (const [name, v] of Object.entries(attributes)) {
      if (v === undefined) dom.removeAttribute(name);
      else dom.setAttribute(name, v);
    }
  }, [editor, id, describedBy, invalid, required, label, pointer]);
  return <EditorContent editor={editor} className={styles.surface} />;
}

function Toolbar({ editor, disabled, onLink }: { editor: Editor; disabled: boolean; onLink: () => void }) {
  const state = useEditorState({
    editor,
    selector: ({ editor: e }) => ({
      strong: e?.isActive("bold") ?? false,
      em: e?.isActive("italic") ?? false,
      code: e?.isActive("code") ?? false,
      link: e?.isActive("link") ?? false,
      hasSelection: e ? !e.state.selection.empty : false,
    }),
  });
  const toggle = (cmd: "toggleBold" | "toggleItalic" | "toggleCode") => () => {
    editor.chain().focus()[cmd]().run();
  };
  return (
    <div role="toolbar" aria-label={t("forms.inline.toolbar")} className={styles.toolbar}>
      <IconButton
        label={t("forms.inline.bold")}
        icon={<BoldIcon size={16} />}
        variant={state.strong ? "secondary" : "ghost"}
        aria-pressed={state.strong}
        disabled={disabled}
        onClick={toggle("toggleBold")}
      />
      <IconButton
        label={t("forms.inline.italic")}
        icon={<ItalicIcon size={16} />}
        variant={state.em ? "secondary" : "ghost"}
        aria-pressed={state.em}
        disabled={disabled}
        onClick={toggle("toggleItalic")}
      />
      <IconButton
        label={t("forms.inline.code")}
        icon={<CodeIcon size={16} />}
        variant={state.code ? "secondary" : "ghost"}
        aria-pressed={state.code}
        disabled={disabled}
        onClick={toggle("toggleCode")}
      />
      <IconButton
        label={t("forms.inline.link")}
        icon={<LinkIcon size={16} />}
        variant={state.link ? "secondary" : "ghost"}
        aria-pressed={state.link}
        disabled={disabled || !(state.hasSelection || state.link)}
        onClick={onLink}
      />
    </div>
  );
}

export function LinkDialog({
  open,
  initial,
  onClose,
  onApply,
  onRemove,
}: {
  open: boolean;
  initial: string | undefined;
  onClose: () => void;
  onApply: (href: string) => void;
  onRemove: () => void;
}) {
  return (
    <Modal open={open} title={t("forms.link.title")} onClose={onClose}>
      <LinkForm initial={initial ?? ""} hasLink={initial !== undefined} onClose={onClose} onApply={onApply} onRemove={onRemove} />
    </Modal>
  );
}

// Mounted only while the dialog is open, so its draft starts fresh each time.
function LinkForm({
  initial,
  hasLink,
  onClose,
  onApply,
  onRemove,
}: {
  initial: string;
  hasLink: boolean;
  onClose: () => void;
  onApply: (href: string) => void;
  onRemove: () => void;
}) {
  const [href, setHref] = useState(initial);
  const [error, setError] = useState<string>();

  function apply() {
    const trimmed = href.trim();
    if (!validHref(trimmed)) {
      setError(t("forms.link.invalid"));
      return;
    }
    onApply(trimmed);
  }

  return (
    <div className={styles.linkForm}>
      <TextField
        label={t("forms.link.address")}
        value={href}
        error={error}
        placeholder="https://…"
        onChange={(e) => {
          setHref(e.target.value);
          setError(undefined);
        }}
        onKeyDown={(e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            apply();
          }
        }}
      />
      <div className={styles.linkActions}>
        {hasLink && (
          <Button variant="ghost" onClick={onRemove}>
            {t("forms.link.remove")}
          </Button>
        )}
        <Button onClick={onClose}>{t("ui.cancel")}</Button>
        <Button variant="primary" onClick={apply}>
          {t("forms.link.apply")}
        </Button>
      </div>
    </div>
  );
}
