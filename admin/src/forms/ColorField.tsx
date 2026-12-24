import type { CSSProperties } from "react";
import { useRef } from "react";
import { t } from "../i18n/t";
import { derive } from "../brand/derive";
import type { TokenSet, Tokens } from "../brand/derive";
import { Field } from "../ui";
import control from "../ui/control.module.css";
import styles from "./brandfields.module.css";

export interface ColorFieldProps {
  label: string;
  hint?: string;
  error?: string;
  required: boolean;
  // "#rrggbb" text; undefined or "" is not set.
  value: unknown;
  // undefined removes the value.
  onChange: (value: unknown) => void;
  pointer: string;
  readOnly?: boolean;
  // "x-openholm-derive": show how the accent comes out in both themes. The dark accent set beside it, if any.
  derived?: { accentDark: string };
}

const hex = /^#[0-9a-fA-F]{6}$/;

// "x-openholm-widget": "color": the colour as typed #rrggbb text, with the browser's picker and a swatch.
export function ColorField({ label, hint, error, required, value, onChange, pointer, readOnly, derived }: ColorFieldProps) {
  const text = typeof value === "string" ? value : "";
  const valid = hex.test(text);
  // While a hex is half typed the previews stay as they were, instead of vanishing on every keystroke.
  const last = useRef<Tokens | null>(null);
  const incomplete = text !== "" && !valid;
  const tokens = derived ? (incomplete ? last.current : derive(text, derived.accentDark)) : null;
  last.current = tokens;
  return (
    <div className={styles.color}>
      <Field label={label} hint={hint} error={error} required={required}>
        {(c) => (
          <div className={styles.row}>
            <span className={styles.well}>
              <span className={[styles.swatch, valid ? "" : styles.swatchEmpty].filter(Boolean).join(" ")} style={valid ? { background: text } : undefined} aria-hidden="true" />
              {/* The browser's picker sits over the swatch, invisible: its dialog opens from the swatch. */}
              <input
                type="color"
                className={styles.picker}
                aria-label={t("forms.color.pick", { label })}
                disabled={readOnly}
                value={valid ? text.toLowerCase() : "#000000"}
                onChange={(e) => onChange(e.target.value)}
              />
            </span>
            <input
              {...c}
              type="text"
              className={`${control.control} ${styles.hex}`}
              data-pointer={pointer}
              placeholder="#rrggbb"
              autoComplete="off"
              spellCheck={false}
              disabled={readOnly}
              value={text}
              onChange={(e) => onChange(e.target.value.trim() === "" ? undefined : e.target.value.trim())}
            />
          </div>
        )}
      </Field>
      {tokens && (
        <div className={styles.previews}>
          <Preview name={t("forms.color.light")} tokens={tokens.light} dark={false} adjusted={tokens.adjustedLight} />
          <Preview name={t("forms.color.dark")} tokens={tokens.dark} dark={true} adjusted={tokens.adjustedDark} />
        </div>
      )}
    </div>
  );
}

// A small card in one theme: a link and an on switch in that theme's derived accent.
function Preview({ name, tokens, dark, adjusted }: { name: string; tokens: TokenSet; dark: boolean; adjusted: boolean }) {
  const accent = { "--preview-accent": tokens["accent"], "--preview-on-accent": tokens["on-accent"] } as CSSProperties;
  return (
    <div role="group" aria-label={name} className={styles.previewCol}>
      <div className={[styles.preview, dark ? styles.previewDark : styles.previewLight].join(" ")}>
        <span data-sample="link" className={styles.sampleLink} style={accent}>
          {t("forms.color.link")}
        </span>
        <span data-sample="switch" className={styles.sampleSwitch} style={accent} aria-hidden="true">
          <span className={styles.sampleKnob} />
        </span>
      </div>
      {adjusted && <span className={styles.note}>{t("forms.color.adjusted")}</span>}
    </div>
  );
}
