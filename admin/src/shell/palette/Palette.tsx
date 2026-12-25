import { Search, X } from "lucide-react";
import type { KeyboardEvent } from "react";
import { useId, useMemo, useState } from "react";
import { createPortal } from "react-dom";
import { useNavigate } from "react-router";
import { t } from "../../i18n/t";
import { IconButton } from "../../ui";
import { usePhone } from "../../ui/usePhone";
import type { Manifest, Me, MeSite } from "../context";
import { keysFor } from "../shortcuts";
import { useTheme } from "../theme";
import { commandsFor } from "./commands";
import styles from "./Palette.module.css";
import { recentItems, rememberRecent } from "./recent";
import type { Result } from "./usePaletteResults";
import { usePaletteResults } from "./usePaletteResults";

interface Props {
  onClose: () => void;
  me: Me;
  site: MeSite;
  manifest: Manifest;
  lang: string;
  locales: string[];
  setLang: (lang: string) => void;
}

// The ⌘K palette: jump to a screen or a document of this site, or run a command (">"). No "All sites" scope:
// search across sites is not built yet.
export function Palette({ onClose, me, site, manifest, lang, locales, setLang }: Props) {
  const uid = useId();
  const phone = usePhone();
  const navigate = useNavigate();
  const [, setTheme] = useTheme();
  const [text, setText] = useState("");
  const [active, setActive] = useState(0);
  const recent = useMemo(() => recentItems(me.id, site.id), [me.id, site.id]);
  const commands = useMemo(
    () => commandsFor({ manifest, me, site, lang, locales, setLang, setTheme, navigate }),
    [manifest, me, site, lang, locales, setLang, setTheme, navigate],
  );
  const groups = usePaletteResults(text, site.id, manifest, lang, commands, recent);
  const flat = groups.flatMap((g) => g.results);
  const at = Math.min(active, flat.length - 1);
  const optionId = (i: number) => `${uid}-o${i}`;

  function choose(r: Result, newTab = false) {
    if (r.route && newTab) {
      window.open(r.route, "_blank", "noopener");
      return;
    }
    onClose();
    if (r.recent) rememberRecent(me.id, site.id, r.recent);
    if (r.run) r.run();
    else if (r.route) void navigate(r.route);
  }

  function onKey(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === "Escape") {
      e.preventDefault();
      onClose();
    } else if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      setActive(Math.max(0, Math.min(flat.length - 1, at + (e.key === "ArrowDown" ? 1 : -1))));
    } else if (e.key === "Enter") {
      e.preventDefault();
      const r = flat[at];
      if (r) choose(r, e.metaKey || e.ctrlKey);
    }
  }

  let n = -1;
  return createPortal(
    <div className={styles.scrim} onMouseDown={(e) => e.target === e.currentTarget && onClose()}>
      <div role="dialog" aria-modal="true" aria-label={t("palette.label")} className={styles.palette}>
        <div className={styles.field}>
          <Search size={16} aria-hidden="true" />
          <input
            autoFocus
            role="combobox"
            aria-expanded="true"
            aria-controls={`${uid}-list`}
            aria-activedescendant={flat[at] ? optionId(at) : undefined}
            aria-label={t("palette.label")}
            placeholder={t("topbar.search")}
            className={styles.input}
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              setActive(0);
            }}
            onKeyDown={onKey}
          />
          {phone && <IconButton label={t("ui.close")} icon={<X size={20} />} onClick={onClose} />}
        </div>
        <div id={`${uid}-list`} role="listbox" aria-label={t("palette.label")} className={styles.list}>
          {groups.map((g) => (
            <div key={g.title} role="group" aria-label={g.title}>
              <div className={styles.groupTitle} aria-hidden="true">
                {g.title}
              </div>
              {g.results.map((r) => {
                n += 1;
                const i = n;
                return (
                  <div
                    key={r.id}
                    id={optionId(i)}
                    role="option"
                    aria-selected={i === at}
                    className={`${styles.option} ${i === at ? styles.on : ""}`}
                    onMouseDown={(e) => e.preventDefault()}
                    onMouseMove={() => setActive(i)}
                    onClick={(e) => choose(r, e.metaKey || e.ctrlKey)}
                  >
                    <span className={styles.label}>{r.label}</span>
                    {r.sub && <span className={styles.sub}>{r.sub}</span>}
                    {r.keys && <kbd className={styles.kbd}>{keysFor(r.keys)}</kbd>}
                  </div>
                );
              })}
            </div>
          ))}
          {flat.length === 0 && <p className={styles.none}>{text.trim() === "" ? t("palette.hint") : t("palette.none", { site: site.name })}</p>}
        </div>
      </div>
    </div>,
    document.body,
  );
}
