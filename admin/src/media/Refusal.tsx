import { X } from "lucide-react";
import { t } from "../i18n/t";
import { IconButton } from "../ui";
import type { MediaKind, Refusal } from "./api";
import styles from "./refusal.module.css";

// The kinds the core takes; each one's file types are the string media.types.<kind> ("JPG, PNG, WebP").
const KINDS: MediaKind[] = ["image", "gif", "svg", "pdf", "video"];

// The second line: the limit, or the types the target takes.
function detailOf(r: Refusal): string {
  if (r.size !== undefined) return t("media.refused.sizeLimit");
  if (r.types && r.types.length < KINDS.length) return t("media.refused.typeOnly", { list: r.types.map((k) => t(`media.types.${k}`)).join(", ") });
  return t("media.refused.typeList");
}

// Why files were not uploaded (a rejected type, or too large): the name and what is wrong, then what is allowed,
// one file per entry. onClose dismisses them; className adds the caller's spacing.
export function Refusals({ list, onClose, className }: { list: Refusal[]; onClose?: () => void; className?: string }) {
  if (list.length === 0) return null;
  return (
    <div className={className ? `${styles.refusals} ${className}` : styles.refusals} role="alert">
      <ul className={styles.refusalList}>
        {list.map((r, i) => (
          <li key={`${r.name}-${i}`} className={styles.refusal}>
            <strong>{r.size !== undefined ? t("media.refused.size", { name: r.name, size: r.size }) : t("media.refused.type", { name: r.name })}</strong>
            <span>{detailOf(r)}</span>
          </li>
        ))}
      </ul>
      {onClose && <IconButton label={t("media.upload.close")} icon={<X size={14} />} onClick={onClose} />}
    </div>
  );
}
