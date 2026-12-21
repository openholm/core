import { Copy } from "lucide-react";
import { t } from "../i18n/t";
import { Button, useToast } from "../ui";
import styles from "./settings.module.css";

// A link to hand over: shown in a read-only field with a Copy button.
export function CopyLink({ label, url }: { label: string; url: string }) {
  const toast = useToast();

  async function copy() {
    try {
      await navigator.clipboard.writeText(url);
      toast.push({ tone: "success", message: t("link.copied") });
    } catch {
      toast.push({ tone: "error", message: t("link.copyFailed") });
    }
  }

  return (
    <div className={styles.copyRow}>
      <label className={styles.copyLabel}>
        <span className={styles.copyName}>{label}</span>
        <input className={styles.copyInput} readOnly value={url} onFocus={(e) => e.currentTarget.select()} />
      </label>
      <Button icon={<Copy size={16} />} onClick={() => void copy()}>
        {t("link.copy")}
      </Button>
    </div>
  );
}
