import { Check, ChevronDown, Globe } from "lucide-react";
import { t } from "../i18n/t";
import { Menu } from "../ui";
import styles from "./TopBar.module.css";

interface Props {
  lang: string;
  locales: string[];
  defaultLocale: string;
  onPick: (lang: string) => void;
}

// The content language of the top bar ("uk-UA · default · 2 languages"); hidden with one language.
export function LanguageMenu({ lang, locales, defaultLocale, onPick }: Props) {
  if (locales.length < 2) return null;
  const isDefault = lang === defaultLocale;
  return (
    <Menu
      label={t("lang.menu", { lang })}
      triggerProps={{ className: styles.ctlButton }}
      trigger={
        <>
          <Globe size={16} aria-hidden="true" />
          <span className={styles.mono}>{lang}</span>
          <span className={styles.langNote}>{t(isDefault ? "lang.noteDefault" : "lang.note", { n: locales.length })}</span>
          <ChevronDown size={16} aria-hidden="true" />
        </>
      }
      items={locales.map((l) => ({
        id: l,
        label: l === defaultLocale ? t("lang.itemDefault", { lang: l }) : l,
        icon: l === lang ? <Check size={16} aria-hidden="true" /> : <span style={{ width: 16 }} aria-hidden="true" />,
        onSelect: () => onPick(l),
      }))}
    />
  );
}
