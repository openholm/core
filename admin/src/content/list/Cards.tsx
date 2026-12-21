import { ImageOff, LayoutGrid, Rows3 } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { t } from "../../i18n/t";
import { rawUrl } from "../../media/drawerApi";
import { Menu } from "../../ui";
import type { MenuItem } from "../../ui";
import type { Entry } from "../useEntry";
import type { Mode } from "./listParams";
import styles from "./Cards.module.css";

// Table | Cards above a content list (no Calendar).
export function ViewToggle({ mode, onChange }: { mode: Mode; onChange: (m: Mode) => void }) {
  const option = (m: Mode, label: string, icon: ReactNode) => (
    <button type="button" aria-pressed={mode === m} className={`${styles.toggle} ${mode === m ? styles.toggleOn : ""}`} onClick={() => onChange(m)}>
      {icon}
      {label}
    </button>
  );
  return (
    <div role="group" aria-label={t("list.view")} className={styles.toggles}>
      {option("table", t("list.view.table"), <Rows3 size={16} aria-hidden="true" />)}
      {option("cards", t("list.view.cards"), <LayoutGrid size={16} aria-hidden="true" />)}
    </div>
  );
}

interface CardsProps {
  label: string;
  site: number;
  rows: Entry[];
  hrefOf: (e: Entry) => string;
  titleOf: (e: Entry) => string;
  // The file id of a row's cover image; null: none (the placeholder).
  coverOf: (e: Entry) => string | null;
  status: (e: Entry) => ReactNode;
  languages: (e: Entry) => ReactNode;
  // The selection box of a row (null: none, a missing row) and its class when picked.
  pick: (e: Entry) => ReactNode;
  pickedClass: (e: Entry) => string | undefined;
  actions: (e: Entry) => MenuItem[];
}

// The cards of a content list (cover, title, "Status · uk ● en ○"); same rows, selection and menu as the table.
export function Cards({ label, site, rows, hrefOf, titleOf, coverOf, status, languages, pick, pickedClass, actions }: CardsProps) {
  return (
    <ul aria-label={label} className={styles.grid}>
      {rows.map((e) => {
        const cover = coverOf(e);
        const items = actions(e);
        return (
          <li key={e.docId || e.id} className={`${styles.card} ${pickedClass(e) ?? ""}`}>
            <div className={styles.cover}>
              {cover ? (
                <img src={rawUrl(site, cover)} alt="" loading="lazy" />
              ) : (
                <span className={styles.noCover}>
                  <ImageOff size={16} aria-hidden="true" />
                  {t("list.noCover")}
                </span>
              )}
              <span className={styles.pick}>{pick(e)}</span>
            </div>
            <div className={styles.body}>
              <Link to={hrefOf(e)} className={styles.title} title={titleOf(e)}>
                {titleOf(e)}
              </Link>
              {items.length > 0 && <Menu label={t("ui.table.rowActionsFor", { name: titleOf(e) })} items={items} />}
            </div>
            <div className={styles.meta}>
              {status(e)}
              {languages(e)}
            </div>
          </li>
        );
      })}
    </ul>
  );
}
