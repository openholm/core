import { ChevronDown, Folder, LayoutGrid, List, Search, Tag, SlidersHorizontal, TriangleAlert } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { t } from "../i18n/t";
import { Button, Checkbox, Menu, Modal, Segmented } from "../ui";
import { usePhone } from "../ui/usePhone";
import type { MediaKind } from "./api";
import type { LibraryFilters, LibrarySort } from "./libraryFilters";
import { KINDS } from "./libraryFilters";
import { GroupMenu } from "./GroupMenu";
import type { MediaStats } from "./libraryApi";
import { useGroups } from "./libraryApi";
import { Popover } from "./Popover";
import styles from "./library.module.css";

const SORTS: LibrarySort[] = ["newest", "oldest", "name", "size"];
// How long typing rests before the search runs.
const SEARCH_WAIT = 250;

export interface Uploader {
  id: number;
  name: string;
}

export interface FiltersProps {
  site: number;
  filters: LibraryFilters;
  set: (change: Partial<LibraryFilters>) => void;
  // Empties the search and the filters.
  clear: () => void;
  stats?: MediaStats;
  // "Uploaded by": the people who uploaded the files shown so far (the caller first).
  uploaders: Uploader[];
  // Empty folders and tags can be renamed and removed (media.manage).
  canManage: boolean;
}

const chip = (on: boolean) => `${styles.chip} ${on ? styles.chipOn : ""}`;

// The search field: it searches once typing rests; Clear filters empties it.
function SearchBox({ value, onSearch }: { value: string; onSearch: (q: string) => void }) {
  const [text, setText] = useState(value);
  const sent = useRef(value);
  useEffect(() => {
    if (value !== sent.current) {
      sent.current = value;
      setText(value);
    }
  }, [value]);
  useEffect(() => {
    if (text.trim() === sent.current) return;
    const id = setTimeout(() => {
      sent.current = text.trim();
      onSearch(text.trim());
    }, SEARCH_WAIT);
    return () => clearTimeout(id);
  }, [text, onSearch]);
  return (
    <label className={styles.search}>
      <Search size={16} aria-hidden="true" />
      <input type="search" aria-label={t("media.lib.search")} placeholder={t("media.lib.search")} value={text} maxLength={200} onChange={(e) => setText(e.target.value)} />
    </label>
  );
}

// The toolbar of the library: search, filter chips, order and view. A phone keeps the search; the rest waits in a sheet.
export function Filters({ site, filters: f, set, clear, stats, uploaders, canManage }: FiltersProps) {
  const phone = usePhone();
  const [sheet, setSheet] = useState(false);
  const kindName = (k: MediaKind) => t(`media.lib.kind.${k}`);
  const typeN = f.kind.length === 1 ? kindName(f.kind[0]!) : f.kind.length > 1 ? String(f.kind.length) : "";
  const byName = uploaders.find((u) => u.id === f.by)?.name ?? (f.by ? String(f.by) : "");
  const open = t("media.lib.dateOpen");
  const dateN = f.from || f.to ? t("media.lib.dateRange", { from: f.from || open, to: f.to || open }) : "";
  const folders = useGroups(site, "folders");
  const tags = useGroups(site, "tags");
  const folderN = f.folder === "none" ? t("media.lib.noFolder") : (folders.data?.find((g) => String(g.id) === f.folder)?.name ?? "");
  const tagN = tags.data?.find((g) => g.id === f.tag)?.name ?? "";
  const search = useCallback((q: string) => set({ q }), [set]);

  const searchBox = <SearchBox value={f.q} onSearch={search} />;

  const chips = (
    <>
      <Popover
        label={t("media.lib.type")}
        triggerClass={chip(f.kind.length > 0)}
        trigger={
          <>
            {t("media.lib.type")} {typeN && <span className={styles.n}>{typeN}</span>}
            <ChevronDown size={14} aria-hidden="true" />
          </>
        }
      >
        {() => (
          <div className={styles.checks}>
            {KINDS.map((k) => (
              <Checkbox
                key={k}
                label={kindName(k)}
                checked={f.kind.includes(k)}
                onChange={(on) => set({ kind: on ? [...f.kind, k] : f.kind.filter((x) => x !== k) })}
              />
            ))}
          </div>
        )}
      </Popover>
      <Popover
        label={t("media.lib.date")}
        triggerClass={chip(dateN !== "")}
        trigger={
          <>
            {t("media.lib.date")} {dateN && <span className={styles.n}>{dateN}</span>}
            <ChevronDown size={14} aria-hidden="true" />
          </>
        }
      >
        {(close) => (
          <div className={styles.dates}>
            <label className={styles.dateField}>
              {t("media.lib.from")}
              <input type="date" value={f.from} max={f.to || undefined} onChange={(e) => set({ from: e.target.value })} />
            </label>
            <label className={styles.dateField}>
              {t("media.lib.to")}
              <input type="date" value={f.to} min={f.from || undefined} onChange={(e) => set({ to: e.target.value })} />
            </label>
            <Button
              size="sm"
              variant="ghost"
              onClick={() => {
                set({ from: "", to: "" });
                close();
              }}
            >
              {t("media.lib.clearDate")}
            </Button>
          </div>
        )}
      </Popover>
      <Popover
        label={t("media.lib.by")}
        triggerClass={chip(f.by > 0)}
        trigger={
          <>
            {t("media.lib.by")} {byName && <span className={styles.n}>{byName}</span>}
            <ChevronDown size={14} aria-hidden="true" />
          </>
        }
      >
        {(close) => (
          <ul className={styles.groupList}>
            {[{ id: 0, name: t("media.lib.anyone") }, ...uploaders].map((u) => (
              <li key={u.id}>
                <button
                  type="button"
                  className={styles.groupPick}
                  aria-current={f.by === u.id || undefined}
                  onClick={() => {
                    set({ by: u.id });
                    close();
                  }}
                >
                  {u.name}
                </button>
              </li>
            ))}
          </ul>
        )}
      </Popover>
      <Popover
        label={t("media.lib.folder")}
        triggerClass={chip(f.folder !== "")}
        trigger={
          <>
            <Folder size={14} aria-hidden="true" />
            {t("media.lib.folder")} {folderN && <span className={styles.n}>{folderN}</span>}
            <ChevronDown size={14} aria-hidden="true" />
          </>
        }
      >
        {(close) => (
          <GroupMenu
            site={site}
            kind="folders"
            active={f.folder}
            editable={canManage}
            extra={[
              { value: "", label: t("media.lib.allFiles") },
              { value: "none", label: t("media.lib.noFolder") },
            ]}
            onPick={(folder) => {
              set({ folder });
              close();
            }}
          />
        )}
      </Popover>
      <Popover
        label={t("media.lib.tag")}
        triggerClass={chip(f.tag > 0)}
        trigger={
          <>
            <Tag size={14} aria-hidden="true" />
            {t("media.lib.tag")} {tagN && <span className={styles.n}>{tagN}</span>}
            <ChevronDown size={14} aria-hidden="true" />
          </>
        }
      >
        {(close) => (
          <GroupMenu
            site={site}
            kind="tags"
            active={f.tag ? String(f.tag) : ""}
            editable={canManage}
            extra={[{ value: "", label: t("media.lib.allFiles") }]}
            onPick={(tag) => {
              set({ tag: Number(tag) || 0 });
              close();
            }}
          />
        )}
      </Popover>
      <button type="button" className={chip(f.unused)} aria-pressed={f.unused} onClick={() => set({ unused: !f.unused })}>
        {t("media.lib.unused")} <span className={styles.n}>{stats?.unused ?? ""}</span>
      </button>
      <button type="button" className={chip(f.missingAlt)} aria-pressed={f.missingAlt} onClick={() => set({ missingAlt: !f.missingAlt })}>
        <TriangleAlert size={14} aria-hidden="true" />
        {t("media.lib.missingAlt")} <span className={styles.n}>{stats?.missingAlt ?? ""}</span>
      </button>
    </>
  );

  const order = (
    <Menu
      label={t(`media.lib.sort.${f.sort}`)}
      menuLabel={t("media.lib.order")}
      trigger={
        <span className={styles.sort}>
          {t(`media.lib.sort.${f.sort}`)}
          <ChevronDown size={14} aria-hidden="true" />
        </span>
      }
      items={SORTS.map((s) => ({ id: s, label: t(`media.lib.sort.${s}`), onSelect: () => set({ sort: s }) }))}
    />
  );

  const view = (
    <Segmented
      label={t("media.lib.view")}
      value={f.view}
      onChange={(v) => set({ view: v === "list" ? "list" : "grid" })}
      options={[
        { value: "grid", label: t("media.lib.grid"), icon: <LayoutGrid size={16} /> },
        { value: "list", label: t("media.lib.list"), icon: <List size={16} /> },
      ]}
    />
  );

  if (phone) {
    // A date range is one filter; the search, the order and the view are not counted.
    const on = [f.kind.length > 0, f.from !== "" || f.to !== "", f.by > 0, f.folder !== "", f.tag > 0, f.unused, f.missingAlt].filter(Boolean).length;
    return (
      <div className={styles.phoneBar}>
        {searchBox}
        <Button icon={<SlidersHorizontal size={16} />} aria-label={on > 0 ? t("list.filtersOn", { n: on }) : t("list.filters")} onClick={() => setSheet(true)}>
          {on > 0 ? on : null}
        </Button>
        <Modal open={sheet} title={t("list.filters")} onClose={() => setSheet(false)} footer={<Button variant="primary" onClick={() => setSheet(false)}>{t("list.filtersDone")}</Button>}>
          <div className={styles.sheet}>
            {chips}
            {on > 0 && (
              <Button variant="ghost" onClick={clear}>
                {t("media.lib.none.clear")}
              </Button>
            )}
            <div className={styles.sheetGroup}>
              <span className={styles.sheetLabel}>{t("media.lib.order")}</span>
              {order}
              <span className={styles.sheetLabel}>{t("media.lib.view")}</span>
              {view}
            </div>
          </div>
        </Modal>
      </div>
    );
  }
  return (
    <>
      <div className={styles.filters}>
        {searchBox}
        {chips}
      </div>
      {order}
      {view}
    </>
  );
}
