import { useEffect, useRef, useState } from "react";
import { Link } from "react-router";
import type { components } from "../api/schema";
import { t } from "../i18n/t";
import styles from "./area.module.css";

type ImpactPage = components["schemas"]["ImpactPage"];

const SHOWN = 5;

// The pages a theme switch affects, one line per language version: "Home (uk): Pricing". A title opens the editor in
// a new tab, so the question stays open. restricted: documents this user may not view, only counted.
export function ImpactPages({ site, pages, restricted }: { site: number; pages: ImpactPage[]; restricted: number }) {
  const [all, setAll] = useState(false);
  const list = useRef<HTMLUListElement>(null);
  const more = pages.length - SHOWN;
  const open = all || more <= 0;

  // The button goes away with the click: focus moves to the first line it brought.
  useEffect(() => {
    if (all) list.current?.children[SHOWN]?.querySelector("a")?.focus();
  }, [all]);

  if (pages.length === 0 && restricted === 0) return null;
  return (
    <>
      {pages.length > 0 && (
        <ul ref={list} className={styles.impactPages}>
          {(open ? pages : pages.slice(0, SHOWN)).map((p) => (
            <li key={`${p.type}|${p.entry}|${p.liveOnly}`}>
              <Link to={`/c/${p.type}/${p.entry}?site=${site}`} target="_blank" rel="noopener">
                {p.title || t("list.untitled")}
              </Link>{" "}
              {t(p.liveOnly ? "theme.impactLiveOnly" : "theme.impactPage", { locale: p.locale, items: p.items.join(", ") })}
            </li>
          ))}
        </ul>
      )}
      {!open && (
        <button type="button" className={styles.impactMore} onClick={() => setAll(true)}>
          {t("theme.impactMore", { n: more })}
        </button>
      )}
      {restricted > 0 && <div className={styles.impactNote}>{t("theme.impactRestricted", { n: restricted })}</div>}
    </>
  );
}
