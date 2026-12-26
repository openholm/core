import { Archive, FileText, Inbox, Layers, OctagonX } from "lucide-react";
import type { ReactNode } from "react";
import { t } from "../i18n/t";
import type { Folder, Folders as FolderData } from "./api";
import styles from "./inbox.module.css";

export interface Selection {
  folder: Folder;
  // 0: all forms.
  form: number;
}

interface FoldersProps {
  data: FolderData | undefined;
  selection: Selection;
  onSelect: (next: Selection) => void;
  host: string;
}

const icons = { inbox: Inbox, spam: OctagonX, archive: Archive };

// The Inbox's part of the section panel: STATUSES — Inbox (unread), Spam (all) and Archive (no number: nothing there
// waits) of the picked form or of all; FORMS — All forms, then each form with its new (unread) messages. A form filters
// the picked status. Trash is not built and not shown.
export function Folders({ data, selection, onSelect, host }: FoldersProps) {
  const counts = selection.form === 0 ? data?.all : data?.forms.find((f) => f.id === selection.form);
  const status = (folder: Folder) => {
    const n = counts === undefined || folder === "archive" ? 0 : folder === "inbox" ? counts.unread : counts.spam;
    const Icon = icons[folder];
    return (
      <Line
        key={folder}
        on={selection.folder === folder}
        icon={<Icon size={16} aria-hidden="true" />}
        name={t(`inbox.folder.${folder}`)}
        n={n}
        onClick={() => onSelect({ folder, form: selection.form })}
      />
    );
  };
  return (
    <nav className={styles.folders} aria-label={t("inbox.folders")}>
      <section className={styles.group}>
        <h2 className={styles.groupTitle}>{t("inbox.statuses")}</h2>
        <ul className={styles.folderList}>
          {status("inbox")}
          {status("spam")}
          {status("archive")}
        </ul>
      </section>
      <section className={styles.group}>
        <h2 className={styles.groupTitle}>{t("inbox.forms")}</h2>
        <ul className={styles.folderList}>
          <Line on={selection.form === 0} icon={<Layers size={16} aria-hidden="true" />} name={t("inbox.allForms")} n={0} onClick={() => onSelect({ folder: selection.folder, form: 0 })} />
          {data?.forms.map((f) => (
            <Line
              key={f.id}
              on={selection.form === f.id}
              icon={<FileText size={16} aria-hidden="true" />}
              name={f.name}
              n={f.unread}
              onClick={() => onSelect({ folder: selection.folder, form: f.id })}
            />
          ))}
        </ul>
      </section>
      <p className={styles.foldersNote}>{t("inbox.footer", { host })}</p>
    </nav>
  );
}

function Line({ on, icon, name, n, onClick }: { on: boolean; icon: ReactNode; name: string; n: number; onClick: () => void }) {
  return (
    <li>
      <button type="button" className={`${styles.folder} ${on ? styles.folderOn : ""}`} aria-current={on ? "page" : undefined} onClick={onClick}>
        {icon}
        <span className={styles.folderName}>{name}</span>
        {n > 0 && <span className={styles.count}>{n}</span>}
      </button>
    </li>
  );
}
