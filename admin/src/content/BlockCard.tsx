import { Lock } from "lucide-react";
import type { ReactNode } from "react";
import { useEffect, useId, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { SchemaForm } from "../forms/SchemaForm";
import type { FieldErrors, Schema } from "../forms/SchemaForm";
import { t } from "../i18n/t";
import type { MenuItem } from "../ui";
import { themeTextFields } from "./draft";
import type { ThemeTexts } from "./draft";
import { ThemeTextForm } from "./ThemeTextForm";
import { Button, Menu } from "../ui";
import { useFormNames } from "../forms-builder/api";
import { MediaLine } from "../media/MediaField";
import { useMediaScope } from "../media/scope";
import { fieldAt } from "./jump";
import type { FieldRow, RowValue } from "./canvas/fieldRows";
import styles from "./BlockCard.module.css";

export interface BlockCardProps {
  // Block name shown in the header and in button labels.
  label: string;
  // The block type's icon (blockIcon), in the box at the left.
  icon: ReactNode;
  // Undefined for a block type this build does not know: the card is locked.
  schema?: Schema;
  data: unknown;
  // One line shown while the card is closed.
  summary: ReactNode;
  // Undefined when the card has nothing to open (a locked block, a block without fields).
  open?: boolean;
  onToggle: () => void;
  errors: FieldErrors;
  // Where the block's data lives in the entry, e.g. /blocks/2/data.
  pointer: string;
  invalid: boolean;
  selected: boolean;
  // Which tested themes show the block, when not all do.
  onlyIn?: string;
  // A word after the name, e.g. "Selected in preview".
  note?: string;
  readOnly: boolean;
  // The ⋯ block menu; undefined: no menu (read-only, or nothing to do).
  menu?: MenuItem[];
  onChange: (data: unknown) => void;
  // The block's texts for single themes and what the form needs for them; without onThemes it offers none.
  themes?: ThemeTexts;
  siteThemes?: { id: string; name: string }[];
  unusedBy?: Record<string, string[]>;
  onThemes?: (themes: ThemeTexts | undefined) => void;
  // The field rows under the closed card (Edit mode); undefined: none.
  rows?: FieldRow[];
  // A field asked for from outside (a click in the preview), as a pointer inside the data, or "/themes/…" for a text of
  // one theme: focused once the form is on screen, then reported by onFocused. A field the form does not have is left
  // alone.
  focus?: string;
  onFocused?: () => void;
  // A phone: the open form is drawn into this element (the block's own screen) and the card stays closed in the text;
  // null until that screen is there. Undefined: a desktop.
  host?: HTMLElement | null;
}

// Controls the form puts focus on when a row names no control of its own.
const FOCUSABLE = "input, textarea, select, button, [contenteditable='true'], [tabindex]:not([tabindex='-1'])";

function FormName({ id }: { id: number }) {
  const scope = useMediaScope();
  return scope ? <FormNameOf site={scope.site} id={id} /> : <>{id}</>;
}

function FormNameOf({ site, id }: { site: number; id: number }) {
  const names = useFormNames(site);
  return <>{names.data?.find((f) => f.id === id)?.name ?? id}</>;
}

// The row's value; its id describes the row's button, whose name is «Edit <field> in <block>».
function RowText({ id, value }: { id: string; value: RowValue }) {
  switch (value.kind) {
    case "text":
      return <span id={id} className={styles.rowValue}>{value.text}</span>;
    case "default":
      return (
        <span id={id} className={styles.rowValue}>
          {value.text} <span className={styles.rowMore}>{t("editor.rows.defaultMark")}</span>
        </span>
      );
    case "empty":
      return <span id={id} className={`${styles.rowValue} ${styles.rowEmpty}`}>{t(value.required ? "editor.rows.emptyRequired" : "editor.rows.emptyOptional")}</span>;
    case "more":
      return <span id={id} className={`${styles.rowValue} ${styles.rowMore}`}>{t("editor.rows.more", { n: value.count })}</span>;
    case "media":
      return (
        <span id={id} className={styles.rowValue}>
          <MediaLine pid={value.pid} alt={value.alt} />
        </span>
      );
    case "form":
      return (
        <span id={id} className={styles.rowValue}>
          <FormName id={value.id} />
        </span>
      );
  }
}

// A structured block inside the canvas: icon, name and summary line, ⋯ menu; a click
// opens the block's schema form inline, Collapse closes it.
export function BlockCard({ label, icon, schema, data, summary, open, onToggle, errors, pointer, invalid, selected, onlyIn, note, readOnly, menu, onChange, themes, siteThemes = [], unusedBy, onThemes, rows, focus, onFocused, host }: BlockCardProps) {
  const locked = schema === undefined;
  const expandable = open !== undefined;
  const hasSummary = summary !== "" && summary !== null && summary !== undefined;
  const body = useRef<HTMLDivElement>(null);
  const rowId = useId();
  // The field a row asked for, focused once the form is on screen.
  const [target, setTarget] = useState<string | null>(null);
  useEffect(() => {
    if (!open || target === null) return;
    const root = body.current;
    setTarget(null);
    if (!root) return;
    const el = fieldAt(root, target) ?? root.querySelector<HTMLElement>(FOCUSABLE);
    el?.focus();
    el?.scrollIntoView?.({ block: "center" });
  }, [open, target]);
  useEffect(() => {
    if (!open || focus === undefined) return;
    const base = focus.startsWith("/themes/") ? pointer.replace(/\/data$/, "") : pointer;
    const el = fieldAt(body.current, `${base}${focus}`);
    el?.focus();
    el?.scrollIntoView?.({ block: "center" });
    onFocused?.();
  }, [open, focus, pointer, onFocused]);
  const phone = host !== undefined;
  // A tap must not put the caret beside the card, which would open the keyboard: the text never sees the press.
  const tap = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = tap.current;
    if (!phone || !el) return;
    const quiet = (e: Event) => {
      if ((e.target as Element).closest("a, button")) return;
      e.preventDefault();
      e.stopPropagation();
    };
    el.addEventListener("mousedown", quiet);
    return () => el.removeEventListener("mousedown", quiet);
  }, [phone]);
  const form = open && schema && (
    <div ref={body} className={phone ? undefined : styles.body}>
      {onThemes ? (
        <ThemeTextForm
          schema={schema}
          data={data}
          themes={themes}
          siteThemes={siteThemes}
          usedBy={(theme) => (siteThemes.some((s) => s.id === theme) ? themeTextFields(schema).filter((n) => !unusedBy?.[theme]?.includes(n)) : undefined)}
          errors={errors}
          pointer={pointer.replace(/\/data$/, "")}
          readOnly={readOnly}
          onData={onChange}
          onThemes={onThemes}
          focus={focus}
        />
      ) : (
        <SchemaForm schema={schema} value={data} onChange={onChange} errors={errors} pointer={pointer} readOnly={readOnly} />
      )}
    </div>
  );
  // What the card in the text shows: on a phone always the closed look.
  const shut = !open || phone;
  const card = (
    <div ref={tap} className={`${styles.card} ${locked ? styles.locked : ""} ${selected ? styles.selected : ""} ${invalid ? styles.invalid : ""}`}>
      <div className={styles.header} onClick={() => expandable && shut && onToggle()}>
        <span className={styles.icon}>{locked ? <Lock size={16} aria-hidden="true" /> : icon}</span>
        <div className={styles.text}>
          <div className={styles.line}>
            <span className={styles.name}>{label}</span>
            {onlyIn && <span className={styles.note}>{onlyIn}</span>}
            {note && <span className={styles.marked}>{note}</span>}
            {locked && <span className={styles.note}>{t("editor.blockUnavailable")}</span>}
          </div>
          {shut && (hasSummary || (readOnly && !locked)) && (
            <div className={styles.summary}>
              {summary}
              {readOnly && !locked && (
                <span className={styles.viewOnly}>
                  {hasSummary ? " · " : ""}
                  {t("editor.card.viewOnly")}
                  <Lock size={12} aria-hidden="true" />
                </span>
              )}
            </div>
          )}
        </div>
        {expandable && !shut && (
          <Button
            size="sm"
            variant="ghost"
            aria-expanded={true}
            aria-label={t("editor.card.collapse", { block: label })}
            onClick={(e) => {
              e.stopPropagation();
              onToggle();
            }}
          >
            {t("editor.card.collapseShort")}
          </Button>
        )}
        {menu && menu.length > 0 && (
          <span className={styles.menu} onClick={(e) => e.stopPropagation()}>
            <Menu label={t("editor.card.menu")} items={menu} />
          </span>
        )}
      </div>
      {phone ? form && host && createPortal(form, host) : form}
    </div>
  );
  if (open !== false || !rows || rows.length === 0) return card;
  return (
    <>
      {card}
      <div className={styles.rows}>
        {rows.map((row, i) => (
          <button
            key={row.key}
            type="button"
            className={styles.row}
            aria-label={t("editor.rows.edit", { field: row.value.kind === "more" ? row.value.list : row.label, block: label })}
            aria-describedby={`${rowId}-${i}`}
            onClick={(e) => {
              e.stopPropagation();
              setTarget(`${pointer}${row.pointer}`);
              onToggle();
            }}
          >
            <span className={styles.rowLabel}>{row.label}</span>
            <RowText id={`${rowId}-${i}`} value={row.value} />
          </button>
        ))}
      </div>
    </>
  );
}
