import { useQueryClient } from "@tanstack/react-query";
import { Check, Pencil, Trash2 } from "lucide-react";
import { useState } from "react";
import { t } from "../i18n/t";
import { IconButton, useToast } from "../ui";
import type { GroupKind, MediaGroup } from "./libraryApi";
import { refreshLibrary, removeGroup, renameGroup, useGroups } from "./libraryApi";
import styles from "./library.module.css";

export interface GroupMenuProps {
  site: number;
  kind: GroupKind;
  // The group shown as chosen: its id, "none", or "" for none chosen.
  active?: string;
  // The first rows: "All files" (no filter), "No folder" (files in none); value "" and "none".
  extra?: { value: string; label: string }[];
  onPick: (value: string, group?: MediaGroup) => void;
  // Empty groups get Rename and Remove (from the filter menu).
  editable?: boolean;
  // Typing a name and Enter makes one (inline from the bulk menu).
  onCreate?: (name: string) => void;
}

// The folders or tags of the library with their file counts (filter and bulk menus).
export function GroupMenu({ site, kind, active = "", extra = [], onPick, editable, onCreate }: GroupMenuProps) {
  const groups = useGroups(site, kind);
  const client = useQueryClient();
  const toast = useToast();
  const [editing, setEditing] = useState<number | null>(null);
  const [name, setName] = useState("");
  const [fresh, setFresh] = useState("");
  const one = kind === "folders" ? "folder" : "tag";

  async function run(action: () => Promise<unknown>) {
    try {
      await action();
      setEditing(null);
      await refreshLibrary(client, site);
    } catch {
      toast.push({ message: t("media.lib.groupFailed"), tone: "error" });
    }
  }

  return (
    <div className={styles.groupMenu}>
      <ul className={styles.groupList}>
        {extra.map((x) => (
          <li key={x.value}>
            <button type="button" className={styles.groupPick} aria-current={active === x.value || undefined} onClick={() => onPick(x.value)}>
              <span className={styles.groupCheck}>{active === x.value && <Check size={14} aria-hidden="true" />}</span>
              {x.label}
            </button>
          </li>
        ))}
        {(groups.data ?? []).map((g) =>
          editing === g.id ? (
            <li key={g.id}>
              <form
                className={styles.groupEdit}
                onSubmit={(e) => {
                  e.preventDefault();
                  if (name.trim() !== "") void run(() => renameGroup(site, kind, g.id, name.trim()));
                }}
              >
                <input
                  className={styles.groupInput}
                  aria-label={t(`media.lib.${one}Name`)}
                  value={name}
                  maxLength={64}
                  onChange={(e) => setName(e.target.value)}
                />
              </form>
            </li>
          ) : (
            <li key={g.id} className={styles.groupRow}>
              <button
                type="button"
                className={styles.groupPick}
                aria-current={active === String(g.id) || undefined}
                onClick={() => onPick(String(g.id), g)}
              >
                <span className={styles.groupCheck}>{active === String(g.id) && <Check size={14} aria-hidden="true" />}</span>
                <span className={styles.groupName}>{g.name}</span> <span className={styles.n}>{g.files}</span>
              </button>
              {editable && g.files === 0 && (
                <>
                  <IconButton
                    label={t("media.lib.rename", { name: g.name })}
                    icon={<Pencil size={14} />}
                    onClick={() => {
                      setEditing(g.id);
                      setName(g.name);
                    }}
                  />
                  <IconButton label={t("media.lib.remove", { name: g.name })} icon={<Trash2 size={14} />} onClick={() => void run(() => removeGroup(site, kind, g.id))} />
                </>
              )}
            </li>
          ),
        )}
      </ul>
      {onCreate && (
        <form
          className={styles.groupEdit}
          onSubmit={(e) => {
            e.preventDefault();
            if (fresh.trim() === "") return;
            onCreate(fresh.trim());
            setFresh("");
          }}
        >
          <input
            className={styles.groupInput}
            aria-label={t(`media.lib.new${one === "folder" ? "Folder" : "Tag"}`)}
            placeholder={t(`media.lib.new${one === "folder" ? "Folder" : "Tag"}`)}
            value={fresh}
            maxLength={64}
            onChange={(e) => setFresh(e.target.value)}
          />
        </form>
      )}
    </div>
  );
}
