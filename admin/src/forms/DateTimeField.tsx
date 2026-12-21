import { Calendar, ChevronLeft, ChevronRight } from "lucide-react";
import type { KeyboardEvent, RefObject } from "react";
import { useContext, useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { t } from "../i18n/t";
import { ShellContext } from "../shell/context";
import { Button, Field, IconButton } from "../ui";
import type { Wall } from "./datetime";
import { addDays, addMonths, formatWall, instantFrom, instantOf, isoOf, monthGrid, monthTitle, parseWall, validZone, wallOf, zoneCity, zoneText } from "./datetime";
import styles from "./DateTimeField.module.css";

// The gap kept between the picker and the window's edge, and between the picker and the field.
const EDGE = 8;
const GAP = 4;

export interface DateTimeFieldProps {
  label: string;
  hint?: string;
  error?: string;
  required: boolean;
  // RFC 3339 text; undefined or "" is empty.
  value: unknown;
  // undefined removes the value.
  onChange: (value: unknown) => void;
  pointer: string;
  readOnly?: boolean;
  // The zone to show and type in; the site's when left out (a sheet may name it outright).
  zone?: string;
  // Shown in an empty field instead of the Auto state (the Schedule sheet's "Not set"): empty is then just empty.
  placeholder?: string;
}

// The site's time zone (manifest site.timeZone), UTC outside the shell.
function useSiteZone(): string {
  const shell = useContext(ShellContext);
  return validZone(shell?.manifest.site.timeZone);
}

// "x-openholm-widget": "datetime": typed or picked as YYYY-MM-DD HH:mm in the site's
// time zone, which is always shown, and stored as RFC 3339 UTC. Empty is the Auto state: the date comes from the
// first publication (blog's publish date).
export function DateTimeField({ label, hint, error, required, value, onChange, pointer, readOnly, zone: named, placeholder }: DateTimeFieldProps) {
  const site = useSiteZone();
  const zone = named === undefined ? site : validZone(named);
  const stored = instantFrom(value);
  const shown = stored ? formatWall(wallOf(stored, zone)) : "";
  // What is typed, while it differs from the stored value; null shows the stored value.
  const [draft, setDraft] = useState<string | null>(null);
  const [focused, setFocused] = useState(false);
  // The typed text is not a date (shown once the field is left).
  const [bad, setBad] = useState(false);
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLDivElement>(null);
  const opener = useRef<HTMLButtonElement>(null);

  const text = draft ?? shown;
  const typed = parseWall(text);
  const empty = text === "";
  // The Auto state is the blog date's; a field with its own placeholder has none.
  const auto = empty && placeholder === undefined;
  const now = new Date();
  const zoneLine = zoneText(zone, stored ?? now);

  function type(next: string) {
    setDraft(next);
    setBad(false);
    if (next.trim() === "") {
      onChange(undefined);
      return;
    }
    const w = parseWall(next);
    if (w) onChange(isoOf(instantOf(w, zone)));
  }

  function close(back = true) {
    setOpen(false);
    if (back) opener.current?.focus();
  }

  const shownError = error ?? (bad ? t("forms.error.pattern") : undefined);
  // Typing names the zone; empty is Auto; a filled field shows the zone's city in the control.
  const help = shownError ? undefined : focused ? t("forms.datetime.typing", { zone: zoneLine }) : auto ? t("forms.datetime.autoHelp") : hint;

  return (
    <Field label={label} hint={help} error={shownError} required={required} aside={auto && !focused ? <span className={styles.auto}>{t("forms.datetime.auto")}</span> : undefined}>
      {(c) => (
        <div ref={wrap} className={styles.wrap}>
          <div className={[styles.ctl, shownError ? styles.invalid : "", readOnly ? styles.disabled : ""].filter(Boolean).join(" ")}>
            <button
              ref={opener}
              type="button"
              className={styles.icon}
              aria-label={t("forms.datetime.pick")}
              aria-expanded={open}
              disabled={readOnly}
              onClick={() => setOpen((o) => !o)}
            >
              <Calendar size={16} aria-hidden="true" />
            </button>
            <input
              {...c}
              {...(shownError ? { "aria-invalid": true } : {})}
              type="text"
              className={styles.input}
              data-pointer={pointer}
              placeholder={placeholder ?? t("forms.datetime.placeholder")}
              autoComplete="off"
              spellCheck={false}
              disabled={readOnly}
              value={text}
              onFocus={() => setFocused(true)}
              onBlur={() => {
                setFocused(false);
                if (draft === null) return;
                if (draft.trim() !== "" && parseWall(draft) === null) setBad(true);
                else setDraft(null);
              }}
              onChange={(e) => type(e.target.value)}
              onKeyDown={(e) => {
                if (e.altKey && e.key === "ArrowDown" && !readOnly) {
                  e.preventDefault();
                  setOpen(true);
                }
              }}
            />
            {typed && <span className={styles.aff}>{zoneCity(zone)}</span>}
          </div>
          {open && (
            <Picker
              zone={zone}
              start={typed ?? (stored ? wallOf(stored, zone) : null)}
              wrap={wrap}
              onClose={close}
              onApply={(w) => {
                setDraft(null);
                setBad(false);
                onChange(isoOf(instantOf(w, zone)));
                close();
              }}
              onClear={() => {
                setDraft(null);
                setBad(false);
                onChange(undefined);
                close();
              }}
            />
          )}
        </div>
      )}
    </Field>
  );
}

type Day = { y: number; m: number; d: number };
const sameDay = (a: Day, b: Day) => a.y === b.y && a.m === b.m && a.d === b.d;
const dayKey = (x: Day) => `${x.y}-${x.m}-${x.d}`;
const pad = (n: number) => String(n).padStart(2, "0");

interface PickerProps {
  zone: string;
  // The time to start from; null: now.
  start: Wall | null;
  // The field: a press outside it closes the picker.
  wrap: RefObject<HTMLDivElement | null>;
  onClose: () => void;
  onApply: (w: Wall) => void;
  onClear: () => void;
}

// The picker popover: month grid (Monday first, today ringed, the chosen day filled), the time in two boxes,
// Now; the zone line, Clear and Apply. Arrows move days, PageUp/PageDown months; ↑↓ in the boxes step 1 h / 5 min.
function Picker({ zone, start, wrap, onClose, onApply, onClear }: PickerProps) {
  const [today] = useState(() => wallOf(new Date(), zone));
  const begin = start ?? { ...today, min: today.min - (today.min % 5) };
  const [chosen, setChosen] = useState<Day>({ y: begin.y, m: begin.m, d: begin.d });
  const [focus, setFocus] = useState<Day>(chosen);
  const [view, setView] = useState({ y: begin.y, m: begin.m });
  const [hour, setHour] = useState(begin.h);
  const [minute, setMinute] = useState(begin.min);
  const grid = useRef<HTMLDivElement>(null);
  // The grid's focus follows the keys, not the first render.
  const moved = useRef(false);
  // Two digits typed into a time box make one value: the first digit waits here for the second.
  const pending = useRef<number | null>(null);
  const pop = useRef<HTMLDivElement>(null);
  // The picker lives in a portal, fixed on the screen, so a scrolling parent (a sheet's body) never clips it; inside a
  // dialog it joins the dialog (its focus trap and stacking), as Menu does.
  const [host] = useState(() => wrap.current?.closest<HTMLElement>('[role="dialog"]') ?? document.body);

  // Under the field, or above it when there is no room under it and more above; bound to the room it has (it
  // scrolls). Follows the field on scroll and resize.
  useLayoutEffect(() => {
    function place() {
      const el = pop.current;
      const field = wrap.current;
      if (!el || !field) return;
      el.style.maxHeight = "";
      const a = field.getBoundingClientRect();
      const m = el.getBoundingClientRect();
      const below = window.innerHeight - a.bottom - GAP - EDGE;
      const above = a.top - GAP - EDGE;
      const up = m.height > below && above > below;
      const room = Math.max(0, Math.floor(up ? above : below));
      const height = Math.min(m.height, room);
      if (m.height > room) el.style.maxHeight = `${room}px`;
      el.style.left = `${Math.max(EDGE, Math.min(a.left, window.innerWidth - EDGE - m.width))}px`;
      el.style.top = `${up ? a.top - GAP - height : a.bottom + GAP}px`;
    }
    place();
    window.addEventListener("resize", place);
    // Capture phase: scroll does not bubble, and any scroll container may move the field.
    window.addEventListener("scroll", place, true);
    return () => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
    };
  }, []);

  useEffect(() => {
    grid.current?.querySelector<HTMLElement>('[tabindex="0"]')?.focus();
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (!wrap.current?.contains(target) && !pop.current?.contains(target)) onClose();
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
    // Once, on opening.
  }, []);
  useEffect(() => {
    if (moved.current) grid.current?.querySelector<HTMLElement>('[tabindex="0"]')?.focus();
  }, [focus]);

  function goTo(next: Day) {
    moved.current = true;
    setFocus(next);
    setView({ y: next.y, m: next.m });
  }
  function month(by: number) {
    const next = addMonths({ ...view, d: Math.min(focus.d, 28) }, by);
    setView({ y: next.y, m: next.m });
    setFocus(addMonths(focus, by));
  }

  function onGridKey(e: KeyboardEvent) {
    const steps: Record<string, () => Day> = {
      ArrowLeft: () => addDays(focus, -1),
      ArrowRight: () => addDays(focus, 1),
      ArrowUp: () => addDays(focus, -7),
      ArrowDown: () => addDays(focus, 7),
      PageUp: () => addMonths(focus, -1),
      PageDown: () => addMonths(focus, 1),
    };
    const step = steps[e.key];
    if (step) {
      e.preventDefault();
      goTo(step());
    } else if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      setChosen(focus);
    }
  }

  // ↑↓ step the box; digits type it: "1" then "5" is 15, a digit that cannot start a two-digit value stands alone;
  // Backspace and Delete erase the last digit.
  function spin(e: KeyboardEvent, value: number, set: (n: number) => void, step: number, size: number) {
    if (/^[0-9]$/.test(e.key)) {
      e.preventDefault();
      const d = Number(e.key);
      const first = pending.current;
      if (first !== null && first * 10 + d < size) {
        set(first * 10 + d);
        pending.current = null;
      } else {
        set(d);
        pending.current = d * 10 < size ? d : null;
      }
      return;
    }
    if (e.key === "ArrowUp" || e.key === "ArrowDown") {
      e.preventDefault();
      pending.current = null;
      set((value + (e.key === "ArrowUp" ? step : -step) + size) % size);
      return;
    }
    // Backspace and Delete take the last digit off (15 → 1, 7 → 0); the digit left waits for the next one.
    if (e.key === "Backspace" || e.key === "Delete") {
      e.preventDefault();
      const left = Math.floor(value / 10);
      set(left);
      pending.current = left > 0 && left * 10 < size ? left : null;
      return;
    }
    // The box always shows a whole value: other characters change nothing.
    if (e.key.length === 1) e.preventDefault();
  }

  // Pasted text (the keys are handled above): its digits, when they make a value of the box.
  function paste(text: string, set: (n: number) => void, size: number) {
    const digits = text.replace(/\D/g, "").slice(-2);
    if (digits !== "" && Number(digits) < size) set(Number(digits));
  }

  const days = monthGrid(view.y, view.m);
  const weeks = Array.from({ length: 6 }, (_, i) => days.slice(i * 7, i * 7 + 7));
  const title = monthTitle(view.y, view.m);
  const wall: Wall = { ...chosen, h: hour, min: minute };

  return createPortal(
    <div
      ref={pop}
      role="dialog"
      aria-label={t("forms.datetime.pick")}
      className={styles.pop}
      // Inline so the popover never lands in flow, even before the stylesheet applies; place() sets top and left.
      style={{ position: "fixed", top: 0, left: 0 }}
      onKeyDown={(e) => {
        if (e.key === "Escape") {
          e.stopPropagation();
          onClose();
        }
      }}
    >
      <div className={styles.head}>
        <IconButton label={t("forms.datetime.prev")} icon={<ChevronLeft size={16} />} onClick={() => month(-1)} />
        <span className={styles.month}>{title}</span>
        <IconButton label={t("forms.datetime.next")} icon={<ChevronRight size={16} />} onClick={() => month(1)} />
      </div>
      <div ref={grid} role="grid" aria-label={title} className={styles.cal} onKeyDown={onGridKey}>
        <div role="row" className={styles.week}>
          {t("forms.datetime.weekdays")
            .split(" ")
            .map((w) => (
              <span key={w} role="columnheader" className={styles.wd}>
                {w}
              </span>
            ))}
        </div>
        {weeks.map((week) => (
          <div key={dayKey(week[0]!)} role="row" className={styles.week}>
            {week.map((x) => {
              const isToday = sameDay(x, today);
              const isChosen = sameDay(x, chosen);
              return (
                <div
                  key={dayKey(x)}
                  role="gridcell"
                  aria-selected={isChosen}
                  tabIndex={sameDay(x, focus) ? 0 : -1}
                  className={[styles.day, x.m !== view.m ? styles.outside : "", isToday ? styles.today : "", isChosen ? styles.chosen : ""].filter(Boolean).join(" ")}
                  onClick={() => {
                    setChosen(x);
                    goTo(x);
                  }}
                >
                  {x.d}
                  {isToday && <span className={styles.sr}>{t("forms.datetime.today")}</span>}
                </div>
              );
            })}
          </div>
        ))}
      </div>
      <div className={styles.time}>
        <span className={styles.timeLabel}>{t("forms.datetime.time")}</span>
        <span className={styles.boxes}>
          <input
            type="text"
            inputMode="numeric"
            role="spinbutton"
            aria-label={t("forms.datetime.hour")}
            aria-valuenow={hour}
            aria-valuemin={0}
            aria-valuemax={23}
            autoComplete="off"
            className={styles.box}
            value={pad(hour)}
            onKeyDown={(e) => spin(e, hour, setHour, 1, 24)}
            onChange={(e) => paste(e.target.value, setHour, 24)}
            onBlur={() => (pending.current = null)}
          />
          <span className={styles.colon} aria-hidden="true">
            :
          </span>
          <input
            type="text"
            inputMode="numeric"
            role="spinbutton"
            aria-label={t("forms.datetime.minute")}
            aria-valuenow={minute}
            aria-valuemin={0}
            aria-valuemax={59}
            autoComplete="off"
            className={styles.box}
            value={pad(minute)}
            onKeyDown={(e) => spin(e, minute, setMinute, 5, 60)}
            onChange={(e) => paste(e.target.value, setMinute, 60)}
            onBlur={() => (pending.current = null)}
          />
        </span>
        <Button
          size="sm"
          className={styles.now}
          onClick={() => {
            const w = wallOf(new Date(), zone);
            setChosen(w);
            goTo(w);
            setHour(w.h);
            setMinute(w.min);
          }}
        >
          {t("forms.datetime.now")}
        </Button>
      </div>
      <div className={styles.foot}>
        <span className={styles.zone}>{t("forms.datetime.siteZone", { zone: zoneText(zone, instantOf(wall, zone)) })}</span>
        <Button size="sm" variant="ghost" onClick={onClear}>
          {t("forms.datetime.clear")}
        </Button>
        <Button size="sm" variant="primary" onClick={() => onApply(wall)}>
          {t("forms.datetime.apply")}
        </Button>
      </div>
    </div>,
    host,
  );
}
