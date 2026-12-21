import { t } from "../i18n/t";
import styles from "./settings.module.css";
import type { Locale } from "./useLocales";

interface Props {
  locales: Locale[];
  // The chosen language codes; empty means every language.
  value: string[];
  onChange: (next: string[]) => void;
  // Who the languages are for: a person's name, or "they" while inviting.
  name: string;
}

// One toggle chip per site language (the languages a member can edit). Nothing chosen = all languages.
export function LocalePicker({ locales, value, onChange, name }: Props) {
  const def = locales.find((l) => l.default);
  const toggle = (code: string) => onChange(locales.map((l) => l.code).filter((c) => (c === code ? !value.includes(c) : value.includes(c))));
  return (
    <div role="group" aria-label={t("people.locales.group")} className={styles.pickBlock}>
      <span className={styles.pickLabel}>{t("people.locales.label", { name })}</span>
      <div className={styles.picks}>
        {locales.map((l) => {
          const on = value.includes(l.code);
          return (
            <button key={l.code} type="button" aria-pressed={on} className={`${styles.pick} ${on ? styles.pickOn : ""}`} onClick={() => toggle(l.code)}>
              {l.code}
            </button>
          );
        })}
        {value.length === 0 && <span className={styles.muted}>{t("people.locales.all")}</span>}
      </div>
      {def && value.length > 0 && !value.includes(def.code) && <p className={styles.note}>{t("people.locales.defaultReadOnly", { locale: def.code })}</p>}
    </div>
  );
}

// Same set, whatever the order.
export function sameLocales(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((c) => b.includes(c));
}
