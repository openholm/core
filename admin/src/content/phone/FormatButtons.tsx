import { Bold, Italic, Link } from "lucide-react";
import type { ReactNode } from "react";
import { t } from "../../i18n/t";
import { IconButton } from "../../ui";
import type { TextFormat } from "../canvas/Canvas";
import styles from "./phone.module.css";

export interface FormatButtonsProps {
  on: TextFormat;
  onBold: () => void;
  onItalic: () => void;
  onLink: () => void;
}

// Bold, Italic and Link of the selected text, in the document's header: beside the text the phone draws its own menu.
export function FormatButtons({ on, onBold, onItalic, onLink }: FormatButtonsProps) {
  const button = (label: string, icon: ReactNode, pressed: boolean, onClick: () => void) => (
    <IconButton label={label} icon={icon} className={styles.formatTool} aria-pressed={pressed} onClick={onClick} />
  );
  return (
    <div
      role="toolbar"
      aria-label={t("forms.inline.toolbar")}
      className={styles.format}
      // Keeps the selection, and with it the keyboard.
      onPointerDown={(e) => e.preventDefault()}
      onMouseDown={(e) => e.preventDefault()}
    >
      {button(t("forms.inline.bold"), <Bold size={20} />, on.bold, onBold)}
      {button(t("forms.inline.italic"), <Italic size={20} />, on.italic, onItalic)}
      {button(t("forms.inline.link"), <Link size={20} />, on.link, onLink)}
    </div>
  );
}
