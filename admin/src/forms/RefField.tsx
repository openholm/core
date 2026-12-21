import { useQueries } from "@tanstack/react-query";
import { ChevronsUpDown, File, GripVertical, Plus, Search, X } from "lucide-react";
import type { DragEvent, KeyboardEvent, ReactNode } from "react";
import { useContext, useEffect, useId, useRef, useState } from "react";
import { pillOf, entriesQuery } from "../content/useEntry";
import type { Entry } from "../content/useEntry";
import { t, tOr } from "../i18n/t";
import { useMediaScope } from "../media/scope";
import { ShellContext } from "../shell/context";
import type { Manifest } from "../shell/context";
import { Button, IconButton, Skeleton, StatusPill, TextField } from "../ui";
import fieldCss from "../ui/Field.module.css";
import { usePlacement } from "./placement";
import styles from "./RefField.module.css";
import { TagsField } from "./TagsField";

export interface RefFieldProps {
  label: string;
  hint?: string;
  error?: string;
  required: boolean;
  // A document id (max 1) or a list of them, in order.
  value: unknown;
  // undefined removes the value; an emptied list is reported as [] (the form drops an optional one).
  onChange: (value: unknown) => void;
  pointer: string;
  // From "x-openholm-ref": the content types a value may name. single: the value is one id (a string), else a list of
  // at most max (0: no limit).
  types: string[];
  single: boolean;
  max: number;
  readOnly?: boolean;
}

// "x-openholm-widget": "ref": a document of the listed types, or an ordered list of them. The picker searches
// their titles; every result shows title, type, language and status, never an id; unpublished documents can be
// chosen (their status says so).
export function RefField(p: RefFieldProps) {
  const scope = useMediaScope();
  // A form shown alone, outside the shell: no site to ask, so the ids are edited as the strings they are.
  if (scope === null) {
    const { label, hint, error, required, value, onChange, pointer, single, max } = p;
    if (single) {
      return <TextField label={label} hint={hint} error={error} required={required} data-pointer={pointer} value={typeof value === "string" ? value : ""} onChange={(e) => onChange(e.target.value)} />;
    }
    return <TagsField label={label} hint={hint} error={error} required={required} value={value} onChange={onChange} pointer={pointer} maxItems={max > 0 ? max : undefined} />;
  }
  return <RefPicker {...p} site={scope.site} self={scope.doc?.id} />;
}

// A document the field can show: its row in the site's default language (a "missing" row when it has none).
interface Doc {
  doc: string;
  type: string;
  entry: Entry;
}

type Collection = Manifest["collections"][string];

// The type's name for one document ("Post"); the type itself without a manifest.
const singular = (c: Collection | undefined, type: string) => (c ? tOr(c.labels?.singular, c.label) : type);
// "posts" for the empty and no-match lines; "documents" for more than one type.
const plural = (c: Collection | undefined, types: string[]) => (types.length === 1 && c ? tOr(c.labels?.plural, c.label).toLowerCase() : t("forms.ref.documents"));

const MAX_RESULTS = 50;
const fold = (s: string) => s.toLocaleLowerCase();
const idsOf = (value: unknown, single: boolean): string[] => {
  if (single) return typeof value === "string" && value !== "" ? [value] : [];
  return Array.isArray(value) ? [...new Set(value.filter((v): v is string => typeof v === "string"))] : [];
};
const move = <T,>(list: T[], from: number, to: number): T[] => {
  const next = [...list];
  const [item] = next.splice(from, 1);
  next.splice(to, 0, item!);
  return next;
};

function RefPicker(props: RefFieldProps & { site: number; self?: string }) {
  const { label, hint, error, required, value, onChange, pointer, types, single, max, readOnly, site, self } = props;
  const uid = useId();
  const labelId = `${uid}-label`;
  // The error and the hint are read with the control that opens the picker, so a 422 at the field is announced.
  const errorId = error ? `${uid}-error` : undefined;
  const hintId = hint ? `${uid}-hint` : undefined;
  const describedBy = [errorId, hintId].filter(Boolean).join(" ") || undefined;
  const shell = useContext(ShellContext);
  const collections = shell?.manifest.collections ?? {};
  const lists = useQueries({ queries: types.map((type) => entriesQuery(site, type)) });
  const loading = lists.some((l) => l.isPending);
  const failed = lists.some((l) => l.isError);
  const docs = new Map<string, Doc>();
  types.forEach((type, i) => {
    for (const entry of lists[i]?.data ?? []) if (entry.docId) docs.set(entry.docId, { doc: entry.docId, type, entry });
  });
  const all = idsOf(value, single);
  // Ids the lists do not have (a trashed document; all of them while the lists load) show nothing and keep their
  // place in the value, as a terms field does.
  const shown = all.map((id) => docs.get(id)).filter((d): d is Doc => d !== undefined);
  const full = !single && max > 0 && all.length >= max;
  const [open, setOpen] = useState(false);
  const opener = useRef<HTMLButtonElement>(null);
  // The row whose handle keeps the focus after a keyboard move.
  const [moved, setMoved] = useState<string | null>(null);
  const list = useRef<HTMLUListElement>(null);
  const dragFrom = useRef<number | null>(null);
  const [dragging, setDragging] = useState<string | null>(null);
  const [dropAt, setDropAt] = useState<number | null>(null);

  // After a keyboard move the moved row's handle keeps the focus; after a pick the field's button has it.
  useEffect(() => {
    if (!moved) return;
    list.current?.querySelector<HTMLElement>(`[data-grip="${moved}"]`)?.focus();
    setMoved(null);
  }, [moved, value]);
  const [refocus, setRefocus] = useState(0);
  useEffect(() => {
    if (refocus > 0) opener.current?.focus();
  }, [refocus]);

  const write = (ids: string[]) => onChange(single ? (ids[0] ?? undefined) : ids);
  const titleOf = (d: Doc) => d.entry.title || t("list.untitled");
  const typeOf = (d: Doc) => singular(collections[d.type], d.type);

  function close() {
    setOpen(false);
    setRefocus((n) => n + 1);
  }

  function onGripKey(e: KeyboardEvent, i: number, id: string) {
    if (!e.altKey || (e.key !== "ArrowUp" && e.key !== "ArrowDown") || readOnly) return;
    e.preventDefault();
    const from = all.indexOf(id);
    const to = from + (e.key === "ArrowUp" ? -1 : 1);
    if (from < 0 || to < 0 || to >= all.length || i < 0) return;
    setMoved(id);
    write(move(all, from, to));
  }

  // Drop before the row at index `at` of the shown rows (shown.length: after the last).
  function drop(at: number) {
    const from = dragFrom.current;
    dragFrom.current = null;
    setDragging(null);
    setDropAt(null);
    if (from === null) return;
    const id = shown[from]!.doc;
    const target = at < shown.length ? shown[at]!.doc : null;
    const rest = all.filter((x) => x !== id);
    const to = target === null ? rest.length : rest.indexOf(target);
    write([...rest.slice(0, to), id, ...rest.slice(to)]);
  }
  function over(e: DragEvent<HTMLLIElement>, i: number) {
    if (dragFrom.current === null) return;
    e.preventDefault();
    const box = e.currentTarget.getBoundingClientRect();
    setDropAt(e.clientY > box.top + box.height / 2 ? i + 1 : i);
  }

  const counter = !single && max > 0 && <span className={styles.cnt}>{`${all.length} / ${max}`}</span>;
  const add = (
    <Button ref={opener} variant="ghost" size="sm" icon={<Plus size={16} />} className={styles.add} data-pointer={pointer} aria-invalid={error ? true : undefined} aria-describedby={describedBy} disabled={readOnly || full} onClick={() => setOpen((o) => !o)}>
      {t("forms.ref.add")}
    </Button>
  );

  let body: ReactNode;
  if (all.length > 0 && loading) {
    body = <Skeleton height={40} />;
  } else if (single) {
    const d = shown[0];
    body = d ? (
      <div className={styles.rr}>
        <span className={styles.gh}>
          <File size={16} aria-hidden="true" />
        </span>
        <span className={styles.t}>{titleOf(d)}</span>
        <span className={styles.m}>{typeOf(d)}</span>
        {!readOnly && (
          <>
            <IconButton ref={opener} label={t("forms.ref.change")} icon={<ChevronsUpDown size={16} />} data-pointer={pointer} aria-invalid={error ? true : undefined} aria-describedby={describedBy} onClick={() => setOpen((o) => !o)} />
            {!required && <IconButton label={t("forms.ref.clear", { label })} icon={<X size={16} />} onClick={() => write([])} />}
          </>
        )}
      </div>
    ) : (
      add
    );
  } else {
    body = (
      <>
        {shown.length > 0 && (
          <ul ref={list} className={styles.rows} aria-label={label}>
            {shown.map((d, i) => (
              <li
                key={d.doc}
                className={[styles.rr, dragging === d.doc ? styles.drag : "", dropAt === i ? styles.before : "", dropAt === i + 1 && i === shown.length - 1 ? styles.after : ""].filter(Boolean).join(" ")}
                draggable={!readOnly}
                onDragStart={(e) => {
                  e.dataTransfer.effectAllowed = "move";
                  e.dataTransfer.setData("text/plain", titleOf(d));
                  dragFrom.current = i;
                  setDragging(d.doc);
                }}
                onDragEnd={() => {
                  dragFrom.current = null;
                  setDragging(null);
                  setDropAt(null);
                }}
                onDragOver={(e) => over(e, i)}
                onDrop={(e) => {
                  e.preventDefault();
                  drop(dropAt ?? i);
                }}
              >
                <button
                  type="button"
                  className={styles.grip}
                  data-grip={d.doc}
                  aria-label={t("forms.ref.move", { title: titleOf(d) })}
                  aria-keyshortcuts="Alt+ArrowUp Alt+ArrowDown"
                  disabled={readOnly}
                  onKeyDown={(e) => onGripKey(e, i, d.doc)}
                >
                  <GripVertical size={16} aria-hidden="true" />
                </button>
                <span className={styles.t}>{titleOf(d)}</span>
                <span className={styles.m}>{typeOf(d)}</span>
                {!readOnly && <IconButton label={t("forms.ref.remove", { title: titleOf(d) })} icon={<X size={16} />} onClick={() => write(all.filter((x) => x !== d.doc))} />}
              </li>
            ))}
          </ul>
        )}
        {add}
      </>
    );
  }

  return (
    <div role="group" aria-labelledby={labelId} aria-describedby={describedBy} className={`${fieldCss.field} ${styles.wrap}`}>
      <div className={fieldCss.labelRow}>
        <span id={labelId} className={fieldCss.label}>
          {label}
          {required && (
            <span className={fieldCss.star} aria-hidden="true">
              {" *"}
            </span>
          )}
        </span>
        {counter}
      </div>
      {body}
      {open && (
        <Popover
          label={label}
          single={single}
          docs={[...docs.values()].filter((d) => d.doc !== self && (single || !all.includes(d.doc)))}
          current={single ? all[0] : undefined}
          room={!single && max > 0 ? max - all.length : Infinity}
          loading={loading}
          failed={failed}
          plural={plural(collections[types[0] ?? ""], types)}
          titleOf={titleOf}
          typeOf={typeOf}
          onClose={close}
          onPick={(ids) => {
            write(single ? ids : [...all, ...ids]);
            close();
          }}
        />
      )}
      {error && (
        <p id={errorId} className={fieldCss.error}>
          {error}
        </p>
      )}
      {hint && (
        <p id={hintId} className={fieldCss.hint}>
          {hint}
        </p>
      )}
    </div>
  );
}

interface PopoverProps {
  label: string;
  single: boolean;
  // The documents that can be picked.
  docs: Doc[];
  // The chosen document of a single reference: marked in the list.
  current?: string;
  // How many more a list takes.
  room: number;
  loading: boolean;
  failed: boolean;
  plural: string;
  titleOf: (d: Doc) => string;
  typeOf: (d: Doc) => string;
  onClose: () => void;
  // One id (single), or the checked ones in the order they were checked.
  onPick: (ids: string[]) => void;
}

// "uk", or "en only" for a document without a row in the site's default language.
function languageOf(d: Doc): { locale: string; status: ReturnType<typeof pillOf> } {
  if (d.entry.status !== "missing") return { locale: d.entry.locale, status: pillOf(d.entry) };
  const own = d.entry.languages?.find((l) => l.status !== "missing");
  return { locale: t("forms.ref.only", { locale: own?.locale ?? "" }), status: own ? pillOf(own) : "draft" };
}

// The picker popover: search, results with title, type · language and status; a list reference checks several
// (with the chosen ones counted: "2 chosen · order in the field", Add 2). ↑↓ move, Enter chooses, Esc closes.
function Popover({ label, single, docs, current, room, loading, failed, plural, titleOf, typeOf, onClose, onPick }: PopoverProps) {
  const uid = useId();
  const pop = useRef<HTMLDivElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const [checked, setChecked] = useState<string[]>([]);
  // Above the field when there is no room under it (a field low in the side panel), its list scrolling when short.
  const placement = usePlacement(pop);

  useEffect(() => {
    search.current?.focus();
    const onDown = (e: MouseEvent) => {
      if (!pop.current?.parentElement?.contains(e.target as Node)) onClose();
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
    // Once, on opening.
  }, []);

  const q = fold(query.trim());
  const found = docs.filter((d) => q === "" || fold(titleOf(d)).includes(q)).slice(0, MAX_RESULTS);
  const at = Math.min(active, found.length - 1);
  const rowId = (i: number) => `${uid}-row-${i}`;

  function choose(d: Doc | undefined) {
    if (!d) return;
    if (single) {
      onPick([d.doc]);
      return;
    }
    setChecked((c) => (c.includes(d.doc) ? c.filter((x) => x !== d.doc) : c.length < room ? [...c, d.doc] : c));
  }

  function onKey(e: KeyboardEvent) {
    switch (e.key) {
      case "ArrowDown":
      case "ArrowUp": {
        e.preventDefault();
        if (found.length === 0) return;
        const next = (at + (e.key === "ArrowDown" ? 1 : -1) + found.length) % found.length;
        setActive(next);
        document.getElementById(rowId(next))?.scrollIntoView?.({ block: "nearest" });
        break;
      }
      case "Enter":
        e.preventDefault();
        choose(found[at]);
        break;
      case "Escape":
        e.preventDefault();
        e.stopPropagation();
        onClose();
        break;
    }
  }

  let results: ReactNode;
  if (loading) {
    results = (
      <div className={styles.loading} aria-busy="true">
        <Skeleton height={12} />
        <Skeleton height={12} width="70%" />
        <Skeleton height={12} width="55%" />
      </div>
    );
  } else if (failed && docs.length === 0) {
    results = <p className={styles.nothing}>{t("forms.ref.loadFailed")}</p>;
  } else if (found.length === 0) {
    results = <p className={styles.nothing}>{q === "" ? t("forms.ref.empty", { plural }) : t("forms.ref.none", { plural, query: query.trim() })}</p>;
  } else {
    results = (
      <div id={`${uid}-list`} role="listbox" aria-label={label} aria-multiselectable={single ? undefined : true} className={styles.ls}>
        {found.map((d, i) => {
          const on = single ? d.doc === current : checked.includes(d.doc);
          const lang = languageOf(d);
          const blocked = !single && !on && checked.length >= room;
          return (
            <div
              key={d.doc}
              id={rowId(i)}
              role="option"
              aria-selected={on}
              aria-disabled={blocked || undefined}
              className={[styles.res, i === at ? styles.on : "", blocked ? styles.blocked : ""].filter(Boolean).join(" ")}
              onMouseEnter={() => setActive(i)}
              // Keeps the focus in the search box.
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => choose(d)}
            >
              {!single && <span className={`${styles.cb} ${on ? styles.cbOn : ""}`} aria-hidden="true" />}
              <span className={styles.t}>{titleOf(d)}</span>
              <span className={styles.m}>{`${typeOf(d)} · ${lang.locale}`}</span>
              <StatusPill status={lang.status} size="sm" />
            </div>
          );
        })}
      </div>
    );
  }

  const placeholder = single ? t("forms.ref.search") : t("forms.ref.searchMany", { label: label.toLocaleLowerCase() });
  return (
    <div ref={pop} role="dialog" aria-label={label} className={placement.up ? `${styles.pk} ${styles.up}` : styles.pk} style={placement.style}>
      <label className={styles.q}>
        <Search size={16} aria-hidden="true" />
        <input
          ref={search}
          type="search"
          role="searchbox"
          aria-label={placeholder}
          aria-controls={`${uid}-list`}
          aria-activedescendant={found.length > 0 && !loading ? rowId(at) : undefined}
          placeholder={placeholder}
          autoComplete="off"
          spellCheck={false}
          value={query}
          onChange={(e) => {
            setQuery(e.target.value);
            setActive(0);
          }}
          onKeyDown={onKey}
        />
      </label>
      {results}
      {!single && (
        <div className={styles.ft}>
          <span>{t("forms.ref.chosen", { n: checked.length })}</span>
          <Button size="sm" variant="primary" disabled={checked.length === 0} onClick={() => onPick(checked)}>
            {t("forms.ref.addN", { n: checked.length })}
          </Button>
        </div>
      )}
    </div>
  );
}
