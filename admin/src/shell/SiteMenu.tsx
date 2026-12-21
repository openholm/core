import { Check, ChevronsUpDown } from "lucide-react";
import type { KeyboardEvent } from "react";
import { useCallback, useId, useState } from "react";
import { useNavigate } from "react-router";
import { t } from "../i18n/t";
import type { MeSite } from "./context";
import { Popover } from "./Popover";
import styles from "./TopBar.module.css";

interface Props {
  sites: MeSite[];
  current: MeSite;
}

// The site's square: its first letter ("k" for site.test).
export function SiteMark({ name }: { name: string }) {
  return (
    <span className={styles.siteMark} aria-hidden="true">
      {name.charAt(0).toUpperCase()}
    </span>
  );
}

// The site selector of the top bar ("Find a site…"): a searchable list of the person's sites; with one site
// only its name, nothing to choose.
export function SiteMenu({ sites, current }: Props) {
  const navigate = useNavigate();
  const uid = useId();
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const close = useCallback(() => {
    setOpen(false);
    setQuery("");
  }, []);

  if (sites.length < 2) {
    return (
      <span className={styles.siteName}>
        <SiteMark name={current.name} />
        {current.name}
      </span>
    );
  }

  const shown = sites.filter((s) => s.name.toLowerCase().includes(query.trim().toLowerCase()));
  const at = Math.min(active, shown.length - 1);

  function pick(site: MeSite) {
    close();
    if (site.id === current.id) return;
    // Each site has its own menu and content, so start from its first screen. The site is applied from the location
    // state once the navigation really happens: a screen with unsaved changes may block it, and then nothing changes.
    void navigate("/", { state: { site: site.id } });
  }

  function onKey(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      const step = e.key === "ArrowDown" ? 1 : -1;
      setActive(Math.max(0, Math.min(shown.length - 1, at + step)));
    } else if (e.key === "Enter") {
      e.preventDefault();
      const site = shown[at];
      if (site) pick(site);
    }
  }

  return (
    <Popover
      open={open}
      onClose={close}
      trigger={
        <button type="button" className={styles.siteButton} aria-label={t("site.switch", { site: current.name })} aria-expanded={open} onClick={() => setOpen((o) => !o)}>
          <SiteMark name={current.name} />
          {current.name}
          <ChevronsUpDown size={14} aria-hidden="true" />
        </button>
      }
    >
      <input
        autoFocus
        role="combobox"
        aria-label={t("site.find")}
        aria-expanded="true"
        aria-controls={`${uid}-list`}
        aria-activedescendant={shown[at] ? `${uid}-${shown[at]!.id}` : undefined}
        placeholder={t("site.find")}
        className={styles.find}
        value={query}
        onChange={(e) => {
          setQuery(e.target.value);
          setActive(0);
        }}
        onKeyDown={onKey}
      />
      <ul id={`${uid}-list`} role="listbox" aria-label={t("site.label")} className={styles.options}>
        {shown.map((s, i) => (
          <li
            key={s.id}
            id={`${uid}-${s.id}`}
            role="option"
            aria-selected={i === at}
            className={`${styles.option} ${i === at ? styles.optionOn : ""}`}
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => pick(s)}
          >
            <SiteMark name={s.name} />
            <span className={styles.grow}>{s.name}</span>
            {s.id === current.id && <Check size={14} aria-hidden="true" />}
          </li>
        ))}
        {shown.length === 0 && <li className={styles.none}>{t("site.none")}</li>}
      </ul>
    </Popover>
  );
}
