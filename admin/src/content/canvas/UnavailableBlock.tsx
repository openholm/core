import { Lock, Trash2 } from "lucide-react";
import { t } from "../../i18n/t";
import { Button } from "../../ui";
import cardStyles from "../BlockCard.module.css";
import styles from "./canvas.module.css";

export interface UnavailableBlockProps {
  // The block type's label ("Pricing").
  label: string;
  // Why it is locked: "Block from theme Product — …", "Not shown by the current theme".
  note: string;
  selected: boolean;
  readOnly: boolean;
  onDelete: () => void;
}

// A block of a theme the site no longer uses or of a module type the site's theme does not render: kept in the
// content as it is and not shown on the website. Locked: no form, and Delete is the only thing to do with it.
export function UnavailableBlock({ label, note, selected, readOnly, onDelete }: UnavailableBlockProps) {
  return (
    <div className={`${cardStyles.card} ${cardStyles.locked} ${selected ? cardStyles.selected : ""}`}>
      <div className={cardStyles.header}>
        <Lock size={14} aria-hidden="true" />
        <span className={cardStyles.name}>{label}</span>
        <span className={`${cardStyles.note} ${styles.otherTheme}`}>{note}</span>
        {!readOnly && (
          <Button
            size="sm"
            variant="ghost"
            icon={<Trash2 size={14} aria-hidden="true" />}
            aria-label={t("editor.blockOtherThemeDelete", { block: label })}
            onClick={onDelete}
          >
            {t("editor.block.delete")}
          </Button>
        )}
      </div>
    </div>
  );
}
