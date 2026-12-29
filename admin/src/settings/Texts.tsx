import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { api } from "../api/client";
import { ApiError, unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { useLeaveGuard } from "../shell/useLeaveGuard";
import { Button, InlineAlert, Segmented, Skeleton, useToast } from "../ui";
import control from "../ui/control.module.css";
import styles from "./area.module.css";
import { PageHead } from "./PageHead";
import type { SaveState } from "./SaveBar";
import { SaveBar, useOnline, useSaveWhenOnline } from "./SaveBar";

type Table = components["schemas"]["StringsOut"];
type Key = components["schemas"]["StringKeyOut"];
type Lang = components["schemas"]["StringLangOut"];
// A text as the server keeps it: a string, or one string per CLDR plural category.
type Text = string | Record<string, string>;
type Filter = "all" | "changed" | "missing" | "unused";

const stringsKey = (site: number) => ["strings", site] as const;
const editKey = (locale: string, key: string) => `${locale}\u0001${key}`;
const CLDR = ["zero", "one", "two", "few", "many", "other"];

// The plural categories a language needs, in CLDR order.
function categories(locale: string): string[] {
  let cats: string[] = ["one", "other"];
  try {
    cats = new Intl.PluralRules(locale).resolvedOptions().pluralCategories;
  } catch {
    // an unknown code: the two forms every language has
  }
  return CLDR.filter((c) => cats.includes(c));
}

// A text with its empty forms dropped; nothing left is "".
function norm(v: unknown): Text {
  if (typeof v === "string") return v;
  if (typeof v !== "object" || v === null) return "";
  const out: Record<string, string> = {};
  for (const [k, s] of Object.entries(v as Record<string, unknown>)) if (typeof s === "string" && s !== "") out[k] = s;
  return Object.keys(out).length === 0 ? "" : out;
}

const same = (a: unknown, b: unknown) => JSON.stringify(norm(a)) === JSON.stringify(norm(b));
const words = (v: unknown): string[] => (typeof v === "string" ? [v] : typeof v === "object" && v !== null ? Object.values(v as Record<string, string>) : []);
const hasOverride = (l: Lang | undefined) => l?.override !== undefined && l.override !== null && norm(l.override) !== "";

function sourceLabel(k: Key): string {
  let s: string;
  if (k.source === "theme") s = t("texts.sourceTheme");
  else if (k.source === "core") s = t("texts.sourceCore");
  else if (k.source === "unused") s = t("texts.sourceUnused");
  else {
    const m = k.module ?? "";
    s = t("texts.sourceModule", { module: m.charAt(0).toUpperCase() + m.slice(1) });
  }
  return k.plural ? `${k.key} · ${s} · ${t("texts.plural")}` : `${k.key} · ${s}`;
}

function isChanged(k: Key): boolean {
  return Object.values(k.langs).some(hasOverride);
}

function isMissing(k: Key, locales: string[]): boolean {
  return k.source !== "unused" && locales.some((l) => k.langs[l]?.missing && !hasOverride(k.langs[l]));
}

// /settings/texts: the texts of the site's theme, modules and core per language, with the site's overrides, saved
// live. themes.manage only.
export function Texts() {
  const { site } = useShell();
  const table = useQuery({
    queryKey: stringsKey(site.id),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/strings", { params: { path: { site: site.id } } })),
  });
  return (
    <div className={styles.page}>
      <PageHead crumb={t("area.crumb", { site: site.name })} title={t("texts.title")} sub={t("texts.sub")} />
      {table.isError ? (
        <InlineAlert tone="error" action={<Button size="sm" onClick={() => void table.refetch()}>{t("common.retry")}</Button>}>
          {t("texts.loadFailed")}
        </InlineAlert>
      ) : table.isPending ? (
        <div role="status" aria-label={t("ui.loading")}>
          <Skeleton height={120} />
        </div>
      ) : (
        <TextsBody key={site.id} table={table.data} />
      )}
    </div>
  );
}

function TextsBody({ table }: { table: Table }) {
  const { site } = useShell();
  const client = useQueryClient();
  const toast = useToast();
  const [edits, setEdits] = useState<Record<string, Text>>({});
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [state, setState] = useState<SaveState>({ kind: "idle" });
  const [filter, setFilter] = useState<Filter>("all");
  const [query, setQuery] = useState("");
  const online = useOnline();
  const changes = Object.keys(edits).length;
  const { dialog } = useLeaveGuard(changes > 0);
  const { locales, keys } = table;

  const counts = useMemo(
    () => ({
      all: keys.length,
      changed: keys.filter(isChanged).length,
      missing: keys.filter((k) => isMissing(k, locales)).length,
      unused: keys.filter((k) => k.source === "unused").length,
    }),
    [keys, locales],
  );

  const q = query.trim().toLowerCase();
  const shown = keys.filter((k) => {
    if (filter === "changed" && !isChanged(k)) return false;
    if (filter === "missing" && !isMissing(k, locales)) return false;
    if (filter === "unused" && k.source !== "unused") return false;
    if (q === "") return true;
    const texts = [k.key, ...Object.values(k.langs).flatMap((l) => [...words(l.default), ...words(l.override)])];
    return texts.some((s) => s.toLowerCase().includes(q));
  });

  const saved = (k: Key, locale: string): Text => norm(k.langs[locale]?.override);
  const current = (k: Key, locale: string): Text => {
    const e = edits[editKey(locale, k.key)];
    return e !== undefined ? e : saved(k, locale);
  };

  function set(k: Key, locale: string, v: Text) {
    const id = editKey(locale, k.key);
    setEdits((prev) => {
      const next = { ...prev };
      if (same(v, saved(k, locale))) delete next[id];
      else next[id] = v;
      return next;
    });
    if (errors[id] !== undefined) {
      const left = { ...errors };
      delete left[id];
      setErrors(left);
      const first = Object.keys(left)[0];
      setState(first === undefined ? { kind: "idle" } : { kind: "invalid", count: Object.keys(left).length, field: first.split("\u0001")[1] ?? "" });
    }
  }

  async function save() {
    // Table order, then language order: the refusals point into this list.
    const sent: { locale: string; key: string; text: Text }[] = [];
    for (const k of keys) for (const l of locales) {
      const e = edits[editKey(l, k.key)];
      if (e !== undefined) sent.push({ locale: l, key: k.key, text: norm(e) });
    }
    setState({ kind: "saving" });
    try {
      const out = unwrap(await api.PUT("/sites/{site}/strings", { params: { path: { site: site.id } }, body: { strings: sent } }));
      client.setQueryData(stringsKey(site.id), out);
      setEdits({});
      setErrors({});
      setState({ kind: "idle" });
      toast.push({ message: t("siteSettings.saved", { host: site.host }), tone: "success" });
    } catch (err) {
      if (err instanceof ApiError && err.status === 422) {
        const found: Record<string, string> = {};
        for (const e of err.problem?.errors ?? []) {
          const i = Number((e.location ?? "").split("/")[2]);
          const s = sent[i];
          if (s) found[editKey(s.locale, s.key)] = e.message ?? "";
        }
        setErrors(found);
        const first = Object.keys(found)[0];
        setState({ kind: "invalid", count: Math.max(1, Object.keys(found).length), field: first?.split("\u0001")[1] ?? t("texts.title") });
      } else {
        setState({ kind: "failed" });
      }
    }
  }
  const requestSave = useSaveWhenOnline(online, () => void save());

  function discard() {
    setEdits({});
    setErrors({});
    setState({ kind: "idle" });
  }

  const busy = state.kind === "saving";
  const options: { value: Filter; label: string }[] = [
    { value: "all", label: t("texts.filterAll", { n: counts.all }) },
    { value: "changed", label: t("texts.filterChanged", { n: counts.changed }) },
    { value: "missing", label: t("texts.filterMissing", { n: counts.missing }) },
    { value: "unused", label: t("texts.filterUnused", { n: counts.unused }) },
  ];

  return (
    <>
      {!online && (
        <InlineAlert tone="warning">
          <b>{t("offline.title")}</b> {t("offline.body")}
        </InlineAlert>
      )}
      <div className={styles.textsTools}>
        <input
          type="search"
          className={`${control.control} ${styles.textsSearch}`}
          aria-label={t("texts.search")}
          placeholder={t("texts.search")}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <div className={styles.textsFilter}>
          <Segmented label={t("texts.filter")} options={options} value={filter} onChange={(v) => setFilter(v as Filter)} />
        </div>
      </div>
      {shown.length === 0 ? (
        <p className={styles.note}>{t("texts.none")}</p>
      ) : (
        shown.map((k) => {
          const label = sourceLabel(k);
          return (
            <section key={k.key} role="group" aria-label={label} className={`${styles.sec} ${styles.textKey}`}>
              <div className={styles.secHead}>
                <h2 className={styles.textKeyTitle}>{label}</h2>
                <span className={styles.spacer} />
                {k.source === "unused" && (
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-label={t("texts.removeKey", { key: k.key })}
                    disabled={busy}
                    onClick={() => {
                      for (const l of locales) if (hasOverride(k.langs[l])) set(k, l, "");
                    }}
                  >
                    {t("texts.remove")}
                  </Button>
                )}
              </div>
              <div className={styles.secBody}>
                {locales.map((l) => (
                  <LangRow
                    key={l}
                    k={k}
                    locale={l}
                    lang={k.langs[l]}
                    value={current(k, l)}
                    edited={edits[editKey(l, k.key)] !== undefined}
                    error={errors[editKey(l, k.key)]}
                    readOnly={busy}
                    onChange={(v) => set(k, l, v)}
                  />
                ))}
              </div>
            </section>
          );
        })
      )}
      {(changes > 0 || state.kind !== "idle") && (
        <SaveBar what="settings" changes={changes} host={site.host} state={state} online={online} onDiscard={discard} onSave={requestSave} />
      )}
      {dialog}
    </>
  );
}

interface LangRowProps {
  k: Key;
  locale: string;
  lang: Lang | undefined;
  value: Text;
  edited: boolean;
  error?: string;
  readOnly: boolean;
  onChange: (v: Text) => void;
}

// One language of a key: the code, its input (one per plural form), and its marks. An empty input shows the
// default text as its placeholder; an unused key shows its override as text, to be removed with the key.
function LangRow({ k, locale, lang, value, edited, error, readOnly, onChange }: LangRowProps) {
  const name = `${k.key} · ${locale}`;
  const overridden = norm(value) !== "";
  const rowClass = `${styles.textRow} ${edited ? styles.textRowEdited : ""}`;
  let marks = null;
  if (!edited && hasOverride(lang)) marks = <span className={styles.textChanged}>{t("texts.changed")}</span>;
  else if (!overridden && lang?.missing && k.source !== "unused")
    marks = <span className={styles.textMissing}>{lang.from ? t("texts.missingFrom", { locale: lang.from }) : t("texts.missing")}</span>;

  let inputs;
  if (k.source === "unused") {
    inputs = <span className={styles.textUnused}>{words(value).join(" / ")}</span>;
  } else if (k.plural) {
    const obj = typeof value === "object" ? value : {};
    const def = typeof lang?.default === "object" && lang.default !== null ? (lang.default as Record<string, string>) : {};
    inputs = (
      <div className={styles.textForms}>
        {categories(locale).map((cat) => (
          <label key={cat} className={styles.textForm}>
            <span className={styles.textFormName}>{cat}</span>
            <input
              type="text"
              className={control.control}
              aria-label={`${name} · ${cat}`}
              aria-invalid={error ? true : undefined}
              placeholder={def[cat] ?? ""}
              readOnly={readOnly}
              value={obj[cat] ?? ""}
              onChange={(e) => {
                // A new override starts from the default's forms: the server wants every form of the language.
                const base = norm(obj) === "" ? Object.fromEntries(categories(locale).map((c) => [c, def[c] ?? ""])) : obj;
                onChange({ ...base, [cat]: e.target.value });
              }}
            />
          </label>
        ))}
      </div>
    );
  } else {
    inputs = (
      <input
        type="text"
        className={control.control}
        aria-label={name}
        aria-invalid={error ? true : undefined}
        placeholder={typeof lang?.default === "string" ? lang.default : k.key}
        readOnly={readOnly}
        value={typeof value === "string" ? value : ""}
        onChange={(e) => onChange(e.target.value)}
      />
    );
  }
  return (
    <div className={rowClass}>
      <span className={styles.textCode} aria-hidden="true">
        {locale}
      </span>
      <div className={styles.textCell}>
        {inputs}
        {marks}
        {overridden && k.source !== "unused" && (
          <Button size="sm" variant="ghost" aria-label={`${t("texts.reset")} ${name}`} disabled={readOnly} onClick={() => onChange("")}>
            {t("texts.reset")}
          </Button>
        )}
      </div>
      {error && <p className={styles.textError}>{error}</p>}
    </div>
  );
}
