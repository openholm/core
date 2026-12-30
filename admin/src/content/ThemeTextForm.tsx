import { X } from "lucide-react";
import { useState } from "react";
import type { ReactNode } from "react";
import { kindOf } from "../forms/fields";
import { fieldLabel } from "../forms/labels";
import { resolveSchema } from "../forms/resolve";
import { SchemaForm } from "../forms/SchemaForm";
import type { FieldErrors, Schema } from "../forms/SchemaForm";
import { t } from "../i18n/t";
import { IconButton, Segmented, TextArea, TextField } from "../ui";
import control from "../ui/control.module.css";
import { isObject, themeTextFields } from "./draft";
import type { ThemeTexts } from "./draft";
import styles from "./ThemeTextForm.module.css";

export interface ThemeTextFormProps {
  schema: Schema;
  data: unknown;
  themes: ThemeTexts | undefined;
  // The themes the site is prepared for, the current one first (manifest site.themes).
  siteThemes: { id: string; name: string }[];
  // The fields each theme uses; undefined for a theme the manifest does not describe: all of them.
  usedBy: (theme: string) => string[] | undefined;
  errors: FieldErrors;
  // "/blocks/2"
  pointer: string;
  readOnly: boolean;
  onData: (data: unknown) => void;
  onThemes: (themes: ThemeTexts | undefined) => void;
  // A field asked for from outside (BlockCard's focus): a theme's text is shown under All themes.
  focus?: string;
}

// The tab of the common texts; a theme id is never empty.
const ALL = "";

// A block's form with its texts for single themes: tabs while the site is prepared for more than one theme or the block
// has such a text, else the schema's form alone.
export function ThemeTextForm({ schema, data, themes, siteThemes, usedBy, errors, pointer, readOnly, onData, onThemes, focus }: ThemeTextFormProps) {
  const [tab, setTab] = useState(ALL);
  const [asked, setAsked] = useState<string>();
  if (focus !== asked) {
    setAsked(focus);
    // A field asked for shows under All themes: the common ones are not on a theme's tab, a theme's text has its row there.
    if (focus !== undefined) setTab(ALL);
  }
  const root = resolveSchema(schema, schema) ?? {};
  const fields = themeTextFields(root);
  const texts = themes ?? {};
  const stored = Object.keys(texts);
  const form = (under?: (name: string) => ReactNode) => (
    <SchemaForm schema={schema} value={data} onChange={onData} errors={errors} pointer={`${pointer}/data`} readOnly={readOnly} under={under} />
  );
  if (fields.length === 0 || (siteThemes.length < 2 && stored.length === 0)) return form();

  const prepared = siteThemes.map((s) => s.id);
  const ids = [...prepared, ...stored.filter((id) => !prepared.includes(id)).sort()];
  const nameOf = (id: string) => siteThemes.find((s) => s.id === id)?.name ?? id;
  const props = root["properties"] as Record<string, unknown>;
  const fieldOf = (name: string) => {
    const sub = resolveSchema(schema, props[name]) ?? {};
    const long = kindOf({ root: schema }, sub) === "textarea";
    const max = typeof sub["maxLength"] === "number" ? sub["maxLength"] : undefined;
    return { label: fieldLabel(sub, name, long ? "textarea" : "text"), long, max };
  };
  const at = (theme: string, name: string) => `${pointer}/themes/${theme}/${name}`;
  const common = isObject(data) ? data : {};

  // The themes with theme's text of name set, or taken away with undefined.
  const put = (theme: string, name: string, value: string | undefined) => {
    const own = { ...texts[theme] };
    if (value === undefined) delete own[name];
    else own[name] = value;
    const next = { ...texts, [theme]: own };
    if (Object.keys(own).length === 0) delete next[theme];
    onThemes(Object.keys(next).length > 0 ? next : undefined);
  };

  // Under All themes: a row below the field per theme that has a text for it. An emptied one stays until removed; the
  // server drops it.
  const rows = (name: string) => {
    if (!fields.includes(name)) return null;
    const { label, long, max } = fieldOf(name);
    return ids
      .filter((id) => texts[id]?.[name] !== undefined)
      .map((id) => {
        const only = t("themeText.onlyIn", { theme: nameOf(id) });
        const error = errors[at(id, name)];
        const props = {
          className: control.control,
          "aria-label": `${label}, ${only}`,
          "aria-invalid": error !== undefined,
          "data-pointer": at(id, name),
          value: texts[id]![name]!,
          maxLength: max,
          disabled: readOnly,
          onChange: (e: { target: { value: string } }) => put(id, name, e.target.value),
        };
        return (
          <div key={id} className={styles.row}>
            <span className={styles.only}>{only}</span>
            {long ? <textarea rows={3} {...props} /> : <input type="text" {...props} />}
            {!readOnly && <IconButton label={t("themeText.remove", { theme: nameOf(id) })} icon={<X size={16} />} onClick={() => put(id, name, undefined)} />}
            {error !== undefined && <p className={styles.error}>{error}</p>}
          </div>
        );
      });
  };

  const shown = ids.includes(tab) ? tab : ALL;
  const used = shown === ALL ? undefined : usedBy(shown);
  const options = [
    { value: ALL, label: t("themeText.all") },
    ...ids.map((id) => {
      const n = Object.values(texts[id] ?? {}).filter((s) => s !== "").length;
      return { value: id, label: n > 0 ? `${nameOf(id)} · ${n}` : nameOf(id) };
    }),
  ];
  return (
    <div className={styles.stack}>
      <div className={styles.strip}>
        <Segmented label={t("themeText.tabs")} options={options} value={shown} onChange={setTab} />
      </div>
      {shown === ALL ? (
        form(rows)
      ) : (
        <fieldset className={styles.theme} disabled={readOnly}>
          <p className={styles.note}>{t("themeText.note", { theme: nameOf(shown) })}</p>
          {fields
            .filter((name) => used?.includes(name) !== false)
            .map((name) => {
              const { label, long, max } = fieldOf(name);
              const Control = long ? TextArea : TextField;
              const value = texts[shown]?.[name] ?? "";
              return (
                <Control
                  key={`${shown}/${name}`}
                  label={label}
                  error={errors[at(shown, name)]}
                  placeholder={typeof common[name] === "string" ? common[name] : ""}
                  maxLength={max}
                  data-pointer={at(shown, name)}
                  value={value}
                  onChange={(e: { target: { value: string } }) => put(shown, name, e.target.value === "" ? undefined : e.target.value)}
                />
              );
            })}
        </fieldset>
      )}
    </div>
  );
}
