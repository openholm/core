import { CircleHelp, Search } from "lucide-react";
import type { ReactNode } from "react";
import { useState } from "react";
import { t } from "../i18n/t";
import { AccountMenu } from "./AccountMenu";
import type { Me, MeSite } from "./context";
import { keysFor } from "./shortcuts";
import { ShortcutsSheet } from "./ShortcutsSheet";
import { SiteMenu } from "./SiteMenu";
import styles from "./TopBar.module.css";

interface Props {
  me: Me;
  site: MeSite | undefined;
  // Opens the palette (⌘K).
  onSearch?: () => void;
  // The content language switcher and the bell, when there is one to show.
  language?: ReactNode;
  bell?: ReactNode;
}

// The top bar of every signed-in screen (48px): Openholm and the site on the left, search in the middle, the
// content language, the bell, help and the account on the right.
export function TopBar({ me, site, onSearch, language, bell }: Props) {
  const [help, setHelp] = useState(false);
  return (
    <header className={styles.bar}>
      <div className={styles.left}>
        <span className={styles.brand}>
          <span className={styles.brandMark} aria-hidden="true">
            O
          </span>
          {t("brand.name").toUpperCase()}
        </span>
        {site && <SiteMenu sites={me.sites} current={site} />}
      </div>
      <div className={styles.center}>
        <button type="button" className={styles.search} onClick={onSearch} disabled={onSearch === undefined} aria-keyshortcuts="Meta+K Control+K">
          <Search size={16} aria-hidden="true" />
          <span className={styles.grow}>{t("topbar.search")}</span>
          <kbd className={styles.kbd}>{keysFor("⌘K")}</kbd>
        </button>
      </div>
      <div className={styles.right}>
        {language}
        {bell}
        <button type="button" className={styles.iconButton} aria-label={t("topbar.help")} onClick={() => setHelp(true)}>
          <CircleHelp size={16} aria-hidden="true" />
        </button>
        <AccountMenu me={me} />
      </div>
      <ShortcutsSheet open={help} onClose={() => setHelp(false)} />
    </header>
  );
}
