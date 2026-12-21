import { ArrowUpRight, EyeOff } from "lucide-react";
import { Link } from "react-router";
import { t } from "../i18n/t";
import { Button, Modal, StatusPill } from "../ui";
import type { MediaItem } from "./api";
import type { MediaUse } from "./drawerApi";
import { docsOf, whereOf } from "./drawerFormat";
import styles from "./drawer.module.css";

export interface DeleteBlockedProps {
  item: MediaItem;
  // Where it is used, as the refused delete listed it.
  uses: MediaUse[];
  locales: string[];
  busy: boolean;
  onClose: () => void;
  onHide: () => void;
}

// A delete the file's uses refuse: where it is used, and Hide from pickers instead.
export function DeleteBlocked({ item, uses, locales, busy, onClose, onHide }: DeleteBlockedProps) {
  const docs = docsOf(uses, locales);
  // Settings, posters and pages the caller cannot open count as places, not documents.
  const others = uses.filter((u) => u.owner !== "entry" || u.restricted).length;
  const n = docs.length + others;
  const where = others === 0 ? (n === 1 ? "media.file.usedInOne" : "media.file.usedIn") : n === 1 ? "media.file.usedInPlace" : "media.file.usedInPlaces";
  return (
    <Modal
      open
      title={t(where, { name: item.name, n })}
      onClose={onClose}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {t("ui.close")}
          </Button>
          {!item.hidden && (
            <Button icon={<EyeOff size={16} />} loading={busy} onClick={onHide}>
              {t("media.file.hide")}
            </Button>
          )}
        </>
      }
    >
      <p className={styles.sheetText}>{t("media.file.blockedBody")}</p>
      {docs.length > 0 && (
        <ul className={styles.blockedList} aria-label={t("media.file.documents")}>
          {docs.map((d) => (
            <li key={d.key} className={`${styles.useBox} ${styles.useHead}`}>
              <div className={styles.useText}>
                <div className={styles.useTitle}>{d.title}</div>
                <div className={styles.useWhere}>
                  <StatusPill size="sm" status={d.status} />
                  <span>{whereOf(d)}</span>
                </div>
              </div>
              <Link className={styles.open} to={d.route}>
                {t("media.file.open")}
                <ArrowUpRight size={14} aria-hidden="true" />
              </Link>
            </li>
          ))}
        </ul>
      )}
      {!item.hidden && (
        <p className={styles.sheetNote}>
          <EyeOff size={16} aria-hidden="true" />
          <span>
            <b>{t("media.file.hide")}</b>{" "}
            {t(others === 0 ? (n === 1 ? "media.file.hideKeepsOne" : "media.file.hideKeeps") : n === 1 ? "media.file.hideKeepsPlace" : "media.file.hideKeepsPlaces", { n })}
          </span>
        </p>
      )}
    </Modal>
  );
}
