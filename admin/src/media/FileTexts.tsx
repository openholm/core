import { t } from "../i18n/t";
import { AltRow } from "./AltRow";
import type { MediaItem } from "./api";
import type { FilePatch, UnfilledUse } from "./drawerApi";
import { capital } from "./drawerFormat";
import styles from "./drawer.module.css";

export interface FileTextsProps {
  item: MediaItem;
  // The site's languages in order.
  locales: string[];
  // "alt text", "link text", "description".
  word: string;
  canManage: boolean;
  // The uses a new default alt did not reach (L1 fill), from the last save.
  unfilled: UnfilledUse[];
  onPatch: (change: FilePatch) => void;
}

// The file's own texts: the default alt per language, filled into uses that have none, and the caption per language
// with one credit.
export function FileTexts({ item, locales, word, canManage, unfilled, onPatch }: FileTextsProps) {
  const text = (loc: string) => item.text[loc] ?? { alt: "", caption: "", credit: "" };
  // One credit for the file: the first language that has one; saved into every language.
  const credit = locales.map((l) => text(l).credit).find((c) => c !== "") ?? "";
  const notSet = t("media.file.notSet");

  return (
    <>
      <section className={styles.sec} aria-label={t("media.file.defaultTitle", { word })}>
        <div className={styles.secTitle}>{capital(t("media.file.defaultTitle", { word }))}</div>
        <p className={styles.help}>{t("media.file.defaultHelp")}</p>
        {!canManage && <p className={styles.readOnly}>{t("media.field.readOnly")}</p>}
        {locales.map((loc) => (
          <AltRow
            key={loc}
            label={loc}
            dot={text(loc).alt !== "" ? "full" : "none"}
            inputLabel={`${capital(t("media.file.defaultTitle", { word }))} · ${loc}`}
            value={text(loc).alt}
            placeholder={notSet}
            readOnly={!canManage}
            onCommit={(alt) => onPatch({ text: { [loc]: { alt } } })}
          />
        ))}
        {unfilled.length > 0 && (
          <div className={`${styles.notes} ${styles.noteWarn}`}>
            <p className={styles.note}>{unfilled.length === 1 ? t("media.file.unfilledOne") : t("media.file.unfilled", { n: unfilled.length })}</p>
            <ul className={styles.unfilled}>
              {unfilled.map((u) => (
                <li key={`${u.type}|${u.entry}`}>
                  {`${[u.title || t("media.file.restrictedTitle"), u.locale].filter(Boolean).join(" · ")} — ${t(`media.file.unfilledWhy.${u.reason}`)}`}
                </li>
              ))}
            </ul>
          </div>
        )}
      </section>
      <section className={styles.sec} aria-label={t("media.file.captionTitle")}>
        <div className={styles.secTitle}>{t("media.file.captionTitle")}</div>
        {locales.map((loc) => (
          <AltRow
            key={loc}
            label={loc}
            inputLabel={`${t("media.file.caption")} · ${loc}`}
            value={text(loc).caption}
            placeholder={notSet}
            readOnly={!canManage}
            onCommit={(caption) => onPatch({ text: { [loc]: { caption } } })}
          />
        ))}
        <AltRow
          label={t("media.file.credit")}
          inputLabel={t("media.file.credit")}
          value={credit}
          placeholder={notSet}
          readOnly={!canManage}
          onCommit={(c) => onPatch({ text: Object.fromEntries(locales.map((l) => [l, { credit: c }])) })}
        />
      </section>
    </>
  );
}
