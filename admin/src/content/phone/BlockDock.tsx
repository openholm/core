import { List, Plus } from "lucide-react";
import { useEffect } from "react";
import { t } from "../../i18n/t";
import { Button } from "../../ui";
import { useKeyboardInset } from "../../ui/useKeyboardInset";
import styles from "./blocks.module.css";

// The buttons under a document on a phone; they make room while the keyboard is open.
export function BlockDock({ onAdd, onBlocks }: { onAdd: () => void; onBlocks: () => void }) {
  const shown = useKeyboardInset() === 0;
  // The toasts stand above the buttons.
  useEffect(() => {
    if (!shown) return;
    const root = document.documentElement.style;
    root.setProperty("--openholm-dock", "calc(61px + env(safe-area-inset-bottom, 0px))");
    return () => void root.removeProperty("--openholm-dock");
  }, [shown]);
  if (!shown) return null;
  return (
    <div className={styles.dock}>
      <Button icon={<Plus size={18} />} onClick={onAdd}>
        {t("editor.phone.add")}
      </Button>
      <Button icon={<List size={18} />} onClick={onBlocks}>
        {t("editor.phone.blocks")}
      </Button>
    </div>
  );
}
