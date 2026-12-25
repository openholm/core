import type { Editor } from "@tiptap/core";
import { useEditorState } from "@tiptap/react";
import { Bold, Italic, Link } from "lucide-react";
import type { ReactNode } from "react";
import { t } from "../../i18n/t";
import { IconButton } from "../../ui";
import styles from "./canvas.module.css";

export interface FormatBarProps {
  editor: Editor;
  onLink: () => void;
}

// The format capsule of a phone: above the keyboard while text is selected, so nothing covers the text while typing.
export function FormatBar({ editor, onLink }: FormatBarProps) {
  const state = useEditorState({ editor, selector: ({ editor: e }) => ({ strong: e.isActive("bold"), em: e.isActive("italic"), link: e.isActive("link") }) });
  const button = (label: string, icon: ReactNode, on: boolean, onClick: () => void) => <IconButton label={label} icon={icon} className={styles.formatTool} aria-pressed={on} onClick={onClick} />;
  return (
    <div
      role="toolbar"
      aria-label={t("forms.inline.toolbar")}
      className={styles.formatBar}
      // Keeps the selection, and with it the keyboard.
      onPointerDown={(e) => e.preventDefault()}
      onMouseDown={(e) => e.preventDefault()}
    >
      {button(t("forms.inline.bold"), <Bold size={18} />, state.strong, () => editor.chain().focus().toggleBold().run())}
      {button(t("forms.inline.italic"), <Italic size={18} />, state.em, () => editor.chain().focus().toggleItalic().run())}
      {button(t("forms.inline.link"), <Link size={18} />, state.link, onLink)}
    </div>
  );
}
