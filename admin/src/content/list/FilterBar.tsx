import { Search, SlidersHorizontal, X } from "lucide-react";
import type { ReactNode } from "react";
import { useState } from "react";
import { t } from "../../i18n/t";
import { Popover } from "../../media/Popover";
import { Button, Checkbox, Modal } from "../../ui";
import { usePhone } from "../../ui/usePhone";
import { shapeWord } from "../coverage";
import type { Shape } from "../coverage";
import list from "../EntryList.module.css";
import type { Entry } from "../useEntry";
import { rowStatus } from "./listModel";
import type { Anchor, ListParams, RowStatus, UpdatedFilter } from "./listParams";
import { rowStatuses } from "./listParams";
import styles from "./FilterBar.module.css";

// A listFields chip as the list draws it (listFields.tsx).
export interface FieldChip {
  name: string;
  label: string;
  applied: boolean;
  text: string;
  clear: () => void;
  node: ReactNode;
}

const shapes: Shape[] = ["full", "half", "draft", "old", "none"];

export function statusWord(s: RowStatus, locale: string): string {
  return s === "missing" ? t("list.status.missingIn", { locale }) : t(`ui.status.${s}`);
}

function anchorWord(a: Anchor): string {
  if ("days" in a) return t("list.updated.lastDays", { n: a.days });
  if ("year" in a) return t("list.updated.thisYear");
  return a.date;
}

export function updatedWord(u: UpdatedFilter): string {
  if (u.op === "between") return t("list.updated.between", { from: u.from, to: u.to });
  if (u.op === "before") return "days" in u.at ? t("list.updated.olderThan", { n: u.at.days }) : t("list.updated.before", { when: anchorWord(u.at) });
  return "date" in u.at ? t("list.updated.after", { when: u.at.date }) : anchorWord(u.at);
}

export function coverageWord(c: NonNullable<ListParams["coverage"]>): string {
  return `${c.locale}: ${c.shapes.map((s) => (s === "old" ? t("lang.outdated") : shapeWord(s))).join(", ")}`;
}

// What the search and the filters say, for "No pages match …": “zzz” + Published.
export function appliedWords(p: ListParams, locale: string, chips: FieldChip[]): string[] {
  return [
    ...(p.q.trim() !== "" ? [`“${p.q.trim()}”`] : []),
    ...(p.status.length > 0 ? [p.status.map((s) => statusWord(s, locale)).join(", ")] : []),
    ...(p.coverage ? [coverageWord(p.coverage)] : []),
    ...(p.updated ? [updatedWord(p.updated)] : []),
    ...chips.filter((c) => c.applied).map((c) => c.text),
  ];
}

interface FilterBarProps {
  params: ListParams;
  set: (patch: Partial<ListParams>, opts?: { replace?: boolean }) => void;
  // Every row of the list (the counts of the Status chip).
  rows: Entry[];
  // The site's languages the rows know; the coverage chip shows with more than one.
  locales: string[];
  // The working language (the "Missing in …" status).
  locale: string;
  plural: string;
  chips: FieldChip[];
  // Save view, at the end of the bar.
  extra?: ReactNode;
}

// The filter bar of a content list: search, Status, Language coverage, Updated, the type's listFields chips, Clear
// all, Save view. Chips filter as they change; an applied one shows its value and ×.
export function FilterBar({ params, set, rows, locales, locale, plural, chips, extra }: FilterBarProps) {
  const phone = usePhone();
  const [open, setOpen] = useState(false);
  const counts = new Map<RowStatus, number>();
  for (const e of rows) counts.set(rowStatus(e), (counts.get(rowStatus(e)) ?? 0) + 1);
  const statuses = rowStatuses.filter((s) => s !== "missing" || locales.length > 1);
  const applied = [params.q.trim() !== "", params.status.length > 0, params.coverage !== null, params.updated !== null, ...chips.map((c) => c.applied)].filter(Boolean).length;
  const chip = (on: boolean) => `${list.chip} ${on ? list.chipOn : ""}`;

  const clearButton = (name: string, onClick: () => void) => (
    <button type="button" className={styles.clear} aria-label={t("list.filter.clearOne", { name })} onClick={onClick}>
      <X size={12} aria-hidden="true" />
    </button>
  );

  const statusText = params.status.length > 0 ? `${t("list.col.status")}: ${params.status.map((s) => statusWord(s, locale)).join(", ")}` : t("list.filter.statusAll");
  const cov = params.coverage;
  // The language the coverage chip looks at: the applied one, else the one picked here, else another than the working one.
  const [pending, setPending] = useState("");
  const pickedLocale = cov?.locale ?? (locales.includes(pending) ? pending : (locales.find((l) => l !== locale) ?? locales[0] ?? ""));

  const quick: { label: string; u: UpdatedFilter }[] = [
    { label: t("list.updated.lastDays", { n: 7 }), u: { op: "after", at: { days: 7 } } },
    { label: t("list.updated.lastDays", { n: 30 }), u: { op: "after", at: { days: 30 } } },
    { label: t("list.updated.thisYear"), u: { op: "after", at: { year: true } } },
    { label: t("list.updated.olderThan", { n: 30 }), u: { op: "before", at: { days: 30 } } },
  ];
  const from = params.updated?.op === "between" ? params.updated.from : params.updated?.op === "after" && "date" in params.updated.at ? params.updated.at.date : "";
  const to = params.updated?.op === "between" ? params.updated.to : params.updated?.op === "before" && "date" in params.updated.at ? params.updated.at.date : "";
  const setDates = (f: string, tt: string) =>
    set({ updated: f && tt ? { op: "between", from: f, to: tt } : f ? { op: "after", at: { date: f } } : tt ? { op: "before", at: { date: tt } } : null });

  const search = (
    <label className={styles.search}>
      <Search size={16} aria-hidden="true" />
      <input
        type="search"
        aria-label={t("list.search", { plural })}
        placeholder={t("list.searchPlaceholder", { plural })}
        value={params.q}
        onChange={(e) => set({ q: e.target.value }, { replace: true })}
      />
    </label>
  );

  const filters = (
    <>
      <span className={styles.chipWrap}>
        <Popover label={t("list.col.status")} triggerClass={chip(true)} trigger={statusText}>
          {() => (
            <div className={list.options}>
              {statuses.map((s) => (
                <div key={s} className={list.option}>
                  <Checkbox
                    label={statusWord(s, locale)}
                    checked={params.status.includes(s)}
                    onChange={(checked) => set({ status: checked ? [...params.status, s] : params.status.filter((x) => x !== s) })}
                  />
                  <span className={list.optionCount} data-count={s}>
                    {counts.get(s) ?? 0}
                  </span>
                </div>
              ))}
            </div>
          )}
        </Popover>
        {params.status.length > 0 && clearButton(t("list.col.status"), () => set({ status: [] }))}
      </span>

      {locales.length > 1 && (
        <span className={styles.chipWrap}>
          <Popover label={t("list.coverage")} triggerClass={chip(cov !== null)} trigger={cov ? coverageWord(cov) : t("list.coverage")}>
            {() => (
              <div className={list.options}>
                <div role="radiogroup" aria-label={t("list.coverage.language")} className={styles.locales}>
                  {locales.map((l) => (
                    <label key={l} className={list.option}>
                      <input
                        type="radio"
                        name="coverage-locale"
                        checked={pickedLocale === l}
                        onChange={() => {
                          setPending(l);
                          if (cov) set({ coverage: { locale: l, shapes: cov.shapes } });
                        }}
                      />
                      {l}
                    </label>
                  ))}
                </div>
                {shapes.map((s) => (
                  <div key={s} className={list.option}>
                    <Checkbox
                      label={s === "old" ? t("lang.outdated") : shapeWord(s)}
                      checked={cov?.shapes.includes(s) ?? false}
                      onChange={(checked) => {
                        const have = cov?.shapes ?? [];
                        const next = checked ? [...have, s] : have.filter((x) => x !== s);
                        set({ coverage: next.length > 0 ? { locale: pickedLocale, shapes: next } : null });
                      }}
                    />
                  </div>
                ))}
              </div>
            )}
          </Popover>
          {cov && clearButton(t("list.coverage"), () => set({ coverage: null }))}
        </span>
      )}

      {chips.map((c) => (
        <span key={c.name} className={styles.chipWrap}>
          {c.node}
          {c.applied && clearButton(c.label, c.clear)}
        </span>
      ))}

      <span className={styles.chipWrap}>
        <Popover
          label={t("list.col.updated")}
          triggerClass={chip(params.updated !== null)}
          trigger={params.updated ? `${t("list.col.updated")}: ${updatedWord(params.updated)}` : t("list.col.updated")}
        >
          {(close) => (
            <div className={list.options}>
              {quick.map((q) => (
                <button
                  key={q.label}
                  type="button"
                  className={`${list.option} ${styles.pick}`}
                  aria-pressed={JSON.stringify(params.updated) === JSON.stringify(q.u)}
                  onClick={() => {
                    set({ updated: q.u });
                    close();
                  }}
                >
                  {q.label}
                </button>
              ))}
              <div className={styles.dates}>
                <label>
                  {t("list.updated.from")}
                  <input type="date" value={from} onChange={(e) => setDates(e.target.value, to)} />
                </label>
                <label>
                  {t("list.updated.to")}
                  <input type="date" value={to} onChange={(e) => setDates(from, e.target.value)} />
                </label>
              </div>
            </div>
          )}
        </Popover>
        {params.updated && clearButton(t("list.col.updated"), () => set({ updated: null }))}
      </span>

      {applied >= 2 && (
        <button
          type="button"
          className={styles.clearAll}
          onClick={() => set({ q: "", status: [], coverage: null, updated: null, fields: {} })}
        >
          {t("list.filter.clearAll")}
        </button>
      )}
    </>
  );

  if (phone) {
    // Everything but the search waits behind one button that tells how many filters are on.
    const on = applied - (params.q.trim() !== "" ? 1 : 0);
    return (
      <div className={styles.bar}>
        {search}
        <Button icon={<SlidersHorizontal size={16} />} aria-label={on > 0 ? t("list.filtersOn", { n: on }) : t("list.filters")} onClick={() => setOpen(true)}>
          {on > 0 ? on : null}
        </Button>
        <Modal open={open} title={t("list.filters")} onClose={() => setOpen(false)} footer={<Button variant="primary" onClick={() => setOpen(false)}>{t("list.filtersDone")}</Button>}>
          <div className={styles.sheet}>
            {filters}
            {extra}
          </div>
        </Modal>
      </div>
    );
  }
  return (
    <div role="group" aria-label={t("list.filters")} className={styles.bar}>
      {search}
      {filters}
      <span className={styles.grow} />
      {extra}
    </div>
  );
}
