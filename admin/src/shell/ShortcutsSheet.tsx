import { t } from "../i18n/t";
import { Modal } from "../ui";
import { keysFor, SHORTCUTS } from "./shortcuts";
import styles from "./TopBar.module.css";

// The "?" of the top bar: every shortcut that works today, with the keys this computer uses.
export function ShortcutsSheet({ open, onClose }: { open: boolean; onClose: () => void }) {
  return (
    <Modal open={open} title={t("shortcuts.title")} onClose={onClose}>
      <table className={styles.keys}>
        <thead>
          <tr>
            <th scope="col">{t("shortcuts.keys")}</th>
            <th scope="col">{t("shortcuts.action")}</th>
            <th scope="col">{t("shortcuts.where")}</th>
          </tr>
        </thead>
        <tbody>
          {SHORTCUTS.map((s) => (
            <tr key={s.label}>
              <td>
                <kbd className={styles.kbd}>{keysFor(s.keys)}</kbd>
              </td>
              <td>{t(s.label)}</td>
              <td className={styles.where}>{t(s.where)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </Modal>
  );
}
