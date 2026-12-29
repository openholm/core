import { ArrowDown, ArrowUp, ChevronDown, ChevronUp, GripVertical, Trash2 } from "lucide-react";
import type { DragEventHandler } from "react";
import { t } from "../i18n/t";
import { Button, Checkbox, IconButton, Repeater, Select, TextField } from "../ui";
import { usePhone } from "../ui/usePhone";
import type { FieldType } from "./api";
import { FIELD_TYPES, MAX_OPTIONS, hasOptions } from "./api";
import type { DraftField, DraftOption } from "./draft";
import { keyFrom, LENGTH, lengthOf, newOption } from "./draft";
import styles from "./forms-builder.module.css";

export interface DragProps {
  marker?: "before" | "after";
  dragging: boolean;
  onDragStart: DragEventHandler<HTMLElement>;
  onDragOver: DragEventHandler<HTMLElement>;
  onDrop: DragEventHandler<HTMLElement>;
  onDragEnd: DragEventHandler<HTMLElement>;
}

export interface FieldRowProps {
  field: DraftField;
  index: number;
  count: number;
  // The language whose texts are shown, and the site's main one.
  locale: string;
  main: string;
  // The key appears in a message: it cannot change.
  locked: boolean;
  open: boolean;
  onToggle: () => void;
  onChange: (next: DraftField) => void;
  onRemove: () => void;
  onMove: (to: number) => void;
  // Server refusals under this field, by pointer relative to it ("/key", "/texts/en/label").
  errors: Record<string, string>;
  // The other fields' keys, for a key made from the label.
  otherKeys: string[];
  drag: DragProps;
}

// "short text · required · ≤ 200": what the row says about the field when it is closed.
function summary(f: DraftField): string {
  const parts = [t(`formBuilder.typeShort.${f.type}`)];
  if (f.required) parts.push(t("formBuilder.required"));
  const explicit = Number(f.maxLength);
  if (f.type === "textarea" || ((f.type === "text" || f.type === "phone") && f.maxLength !== "")) {
    parts.push(t("formBuilder.upTo", { n: f.maxLength !== "" && Number.isFinite(explicit) ? explicit : LENGTH.long.def }));
  }
  return parts.join(" · ");
}

export function FieldRow(p: FieldRowProps) {
  const phone = usePhone();
  const { field: f, locale, main } = p;
  const structure = locale === main;
  const own = f.texts[locale] ?? { label: "" };
  const base = f.texts[main] ?? { label: "" };
  const name = own.label || base.label || t("formBuilder.field.untitled");
  const failed = Object.keys(p.errors).length > 0;
  const lang = locale.toUpperCase();
  const err = (k: string) => p.errors[k];
  const hasPlaceholder = f.type === "text" || f.type === "email" || f.type === "phone" || f.type === "textarea" || f.type === "number";

  const patch = (over: Partial<DraftField>) => p.onChange({ ...f, ...over });
  const setText = (key: "label" | "help" | "placeholder", value: string) =>
    p.onChange({
      ...f,
      texts: { ...f.texts, [locale]: { ...own, [key]: value } },
      // A key made from the label follows it, until the author types one (a loaded field never changes its key).
      ...(key === "label" && locale === main && !f.keyTouched ? { key: keyFrom(value, p.otherKeys) } : {}),
    });
  const setOption = (o: DraftOption, value: string) =>
    patch({ options: f.options.map((x) => (x.uid === o.uid ? { ...x, labels: { ...x.labels, [locale]: value } } : x)) });

  // A text of another language is "missing" when the main one has it and this does not.
  const missing = (baseText: string | undefined, ownText: string | undefined) => !structure && (baseText ?? "") !== "" && (ownText ?? "") === "";
  const fallback = (baseText: string | undefined) => (structure ? undefined : baseText || undefined);
  // Said in words too, not by the tint alone: the hint is read with the field.
  const missingHint = (baseText: string | undefined, ownText: string | undefined) =>
    missing(baseText, ownText) ? t("formBuilder.missingIn", { lang }) : undefined;

  const optionList = structure ? (
    <div className={styles.fieldBlock}>
      <span className={styles.subLabel}>{t("formBuilder.options", { lang })}</span>
      <Repeater
        items={f.options}
        getKey={(o) => o.uid}
        getLabel={(_, i) => t("formBuilder.option", { n: i + 1 })}
        addLabel={t("formBuilder.option.add")}
        max={MAX_OPTIONS}
        empty={<p className={styles.help}>{t("formBuilder.options.empty")}</p>}
        onAdd={() => patch({ options: [...f.options, newOption(f.options)] })}
        onChange={(options) => patch({ options })}
        renderItem={(o, i) => (
          <TextField
            label={t("formBuilder.optionLang", { n: i + 1, lang })}
            value={o.labels[locale] ?? ""}
            error={err(`/options/${i}/labels/${locale}`) ?? err(`/options/${i}/id`)}
            onChange={(e) => setOption(o, e.target.value)}
          />
        )}
      />
      {err("/options") && <p className={styles.error}>{err("/options")}</p>}
    </div>
  ) : (
    <div className={styles.fieldBlock}>
      <span className={styles.subLabel}>{t("formBuilder.options", { lang })}</span>
      {f.options.map((o, i) => (
        <div key={o.uid} className={missing(o.labels[main], o.labels[locale]) ? styles.missing : undefined}>
          <TextField
            label={t("formBuilder.optionLang", { n: i + 1, lang })}
            placeholder={o.labels[main]}
            hint={missingHint(o.labels[main], o.labels[locale])}
            value={o.labels[locale] ?? ""}
            error={err(`/options/${i}/labels/${locale}`)}
            onChange={(e) => setOption(o, e.target.value)}
          />
        </div>
      ))}
    </div>
  );

  return (
    <li
      className={`${styles.row} ${p.open ? styles.rowOpen : ""} ${failed ? styles.rowFailed : ""} ${p.drag.dragging ? styles.dragging : ""} ${p.drag.marker ? styles[p.drag.marker] : ""}`}
      onDragOver={p.drag.onDragOver}
      onDrop={p.drag.onDrop}
    >
      <div className={styles.rowHead}>
        {structure && !phone && (
          <span
            className={styles.handle}
            draggable
            data-testid={`handle-${p.index}`}
            title={t("formBuilder.drag")}
            onDragStart={p.drag.onDragStart}
            onDragEnd={p.drag.onDragEnd}
          >
            <GripVertical size={16} aria-hidden="true" />
          </span>
        )}
        <button type="button" className={styles.rowToggle} aria-expanded={p.open} onClick={p.onToggle}>
          <b className={styles.rowName}>{name}</b>{" "}
          <span className={styles.rowMeta}>· {summary(f)}</span>
          {failed && <span className={styles.rowProblem}>{t("formBuilder.field.problem")}</span>}
          {p.open ? <ChevronUp size={16} aria-hidden="true" /> : <ChevronDown size={16} aria-hidden="true" />}
        </button>
        {structure && (
          <>
            <IconButton label={t("formBuilder.field.up", { name })} icon={<ArrowUp size={16} />} disabled={p.index === 0} onClick={() => p.onMove(p.index - 1)} />
            <IconButton
              label={t("formBuilder.field.down", { name })}
              icon={<ArrowDown size={16} />}
              disabled={p.index === p.count - 1}
              onClick={() => p.onMove(p.index + 1)}
            />
          </>
        )}
      </div>
      {p.open && (
        <div className={styles.rowBody}>
          <div className={styles.grid2}>
            <div className={missing(base.label, own.label) ? styles.missing : undefined}>
              <TextField
                label={t("formBuilder.label", { lang })}
                value={own.label}
                placeholder={fallback(base.label)}
                hint={missingHint(base.label, own.label)}
                error={err(`/texts/${locale}/label`)}
                onChange={(e) => setText("label", e.target.value)}
              />
            </div>
            {structure && (
              <Select
                label={t("formBuilder.type")}
                value={f.type}
                options={FIELD_TYPES.map((v) => ({ value: v, label: t(`formBuilder.type.${v}`) }))}
                error={err("/type")}
                onChange={(v) => patch({ type: v as FieldType })}
              />
            )}
          </div>
          {hasOptions(f.type) && optionList}
          {structure && (f.type === "text" || f.type === "phone" || f.type === "textarea") && (
            <TextField
              type="number"
              label={t("formBuilder.maxLength")}
              hint={t("formBuilder.maxLengthHint", { def: lengthOf(f.type).def, max: lengthOf(f.type).max })}
              min={1}
              max={lengthOf(f.type).max}
              step={1}
              inputMode="numeric"
              placeholder={String(lengthOf(f.type).def)}
              value={f.maxLength}
              error={err("/maxLength")}
              onChange={(e) => patch({ maxLength: e.target.value })}
            />
          )}
          {structure && f.type === "number" && (
            <div className={styles.grid3}>
              <TextField type="number" label={t("formBuilder.min")} value={f.min} error={err("/min")} onChange={(e) => patch({ min: e.target.value })} />
              <TextField type="number" label={t("formBuilder.max")} value={f.max} error={err("/max")} onChange={(e) => patch({ max: e.target.value })} />
              <TextField type="number" label={t("formBuilder.step")} value={f.step} error={err("/step")} onChange={(e) => patch({ step: e.target.value })} />
            </div>
          )}
          {structure && f.type === "date" && (
            <div className={styles.grid2}>
              <TextField type="date" label={t("formBuilder.minDate")} value={f.minDate} error={err("/minDate")} onChange={(e) => patch({ minDate: e.target.value })} />
              <TextField type="date" label={t("formBuilder.maxDate")} value={f.maxDate} error={err("/maxDate")} onChange={(e) => patch({ maxDate: e.target.value })} />
            </div>
          )}
          <div className={styles.grid2}>
            <div className={missing(base.help, own.help) ? styles.missing : undefined}>
              <TextField
                label={t("formBuilder.help", { lang })}
                value={own.help ?? ""}
                placeholder={fallback(base.help) ?? t("formBuilder.optional")}
                hint={missingHint(base.help, own.help)}
                error={err(`/texts/${locale}/help`)}
                onChange={(e) => setText("help", e.target.value)}
              />
            </div>
            {hasPlaceholder && (
              <div className={missing(base.placeholder, own.placeholder) ? styles.missing : undefined}>
                <TextField
                  label={t("formBuilder.placeholder", { lang })}
                  value={own.placeholder ?? ""}
                  placeholder={fallback(base.placeholder) ?? t("formBuilder.optional")}
                  hint={missingHint(base.placeholder, own.placeholder)}
                  error={err(`/texts/${locale}/placeholder`)}
                  onChange={(e) => setText("placeholder", e.target.value)}
                />
              </div>
            )}
          </div>
          {structure && (
            <>
              <Checkbox label={t("formBuilder.required")} checked={f.required} onChange={(required) => patch({ required })} />
              <TextField
                label={t("formBuilder.key")}
                hint={p.locked ? t("formBuilder.key.locked") : t("formBuilder.key.hint")}
                disabled={p.locked}
                spellCheck={false}
                value={f.key}
                error={err("/key")}
                onChange={(e) => patch({ key: e.target.value, keyTouched: true })}
              />
              <div>
                <Button variant="ghost" icon={<Trash2 size={16} />} onClick={p.onRemove}>
                  {t("formBuilder.field.remove")}
                </Button>
              </div>
            </>
          )}
        </div>
      )}
    </li>
  );
}
