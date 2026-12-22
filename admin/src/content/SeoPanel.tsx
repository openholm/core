import { useQuery } from "@tanstack/react-query";
import { ChevronDown, ChevronRight } from "lucide-react";
import { useId, useState } from "react";
import { api } from "../api/client";
import { unwrap } from "../api/errors";
import { SchemaForm } from "../forms/SchemaForm";
import type { FieldErrors, Schema } from "../forms/SchemaForm";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Switch, TextField } from "../ui";
import control from "../ui/control.module.css";
import { Warning } from "./coverage";
import { Section } from "./DocPanel";
import type { BlockDef, MetaField } from "./draft";
import { isObject } from "./draft";
import styles from "./SeoPanel.module.css";
import { cutText, lengthOf, summaryOf } from "./summary";
import type { PanelState } from "./usePanel";

// What search engines show of a description.
const HINT = 160;
// What search engines show of a title, the site name included.
const TITLE_HINT = 60;
// The seo settings' default title pattern (openholm.com/modules/seo), used when the settings cannot be read.
const DEFAULT_PATTERN = "{page} — {site}";
// The fields under "More", in the order the design gives; the SEO title and noindex have their own controls.
const MORE = ["socialTitle", "socialDescription", "image", "canonical"];

const text = (v: unknown) => (typeof v === "string" ? v : "");

// A pointer into the seo object, which only this section shows.
export const inSeo = (pointer: string) => pointer.startsWith("/fields/seo/");
// A pointer into a field under "More".
export const inMore = (pointer: string) => MORE.some((m) => pointer === `/fields/seo/${m}` || pointer.startsWith(`/fields/seo/${m}/`));

// The site's title pattern; only groups the user may edit are listed, so others see the default.
function useTitlePattern(site: number, enabled: boolean): string {
  const q = useQuery({
    queryKey: ["settings", site] as const,
    queryFn: async () => unwrap(await api.GET("/sites/{site}/settings", { params: { path: { site } } })) ?? [],
    enabled,
    staleTime: 60_000,
  });
  const seo = q.data?.find((g) => g.id === "seo")?.value;
  const pattern = isObject(seo) ? seo["titlePattern"] : undefined;
  return typeof pattern === "string" ? pattern : DEFAULT_PATTERN;
}

// How the site names the page in <title>: on the home page its own title as it is (seo.title, else the site name),
// else through the pattern.
export function seoTitle(pattern: string, page: string, site: string, home: boolean): string {
  if (home) return page;
  if (pattern.trim() === "") return page;
  return pattern.replaceAll("{page}", page).replaceAll("{site}", site);
}

// Problems of the section: no description of its own or one longer than Google shows (only when the type has a
// description field to fill), and each invalid seo field.
export function seoIssues(description: string, errors: FieldErrors, hasField = true): number {
  const n = lengthOf(description.trim());
  return (hasField && (n === 0 || n > HINT) ? 1 : 0) + Object.keys(errors).filter(inSeo).length;
}

export interface SeoPanelProps {
  // The schema of the `seo` object (module seo's fragment).
  schema: Schema;
  fields: Record<string, unknown>;
  onFields: (value: unknown) => void;
  titleField: string;
  // The field holding the meta description ("description", "summary"); null when the type has none.
  meta: MetaField | null;
  blocks: unknown[];
  defs: Record<string, BlockDef>;
  // The page's public address, language prefix included ("/uk/about").
  address: string;
  home: boolean;
  errors: FieldErrors;
  readOnly: boolean;
  state: PanelState;
  // Goes up each time a jump goes to a field under More: it opens, also after the author closed it.
  moreAsk: number;
}

// The SEO section of the panel: the Google result and social card, the meta description with its counter, "Hide
// from search engines", and social text, social image and canonical behind More.
export function SeoPanel(p: SeoPanelProps) {
  const { site, manifest } = useShell();
  const open = p.state.expanded.has("seo");
  const pattern = useTitlePattern(site.id, open);
  const [more, setMore] = useState(false);
  const [asked, setAsked] = useState(0);
  if (p.moreAsk !== asked) {
    setAsked(p.moreAsk);
    setMore(true);
  }
  const descId = useId();
  const helpId = useId();

  const seo = isObject(p.fields["seo"]) ? p.fields["seo"] : {};
  const field = p.meta;
  const description = field ? text(p.fields[field.name]) : "";
  const generated = open ? summaryOf(p.blocks, p.defs) : "";
  const length = lengthOf(description);
  const over = length > HINT;
  const issues = seoIssues(description, p.errors, field !== null);
  // The home page's title is its seo.title, else the site name (seo.Head on the site).
  const own = text(seo["title"]).trim();
  // What stands in for an empty SEO title: the site name on the home page, else the page title.
  const fallback = p.home ? manifest.site.name : text(p.fields[p.titleField]).trim() || t("list.untitled");
  const page = own || fallback;
  const fullTitle = seoTitle(pattern, page, manifest.site.name, p.home);
  const path = p.address.split("/").filter(Boolean);
  const moreErrors = Object.keys(p.errors).some(inMore);
  const showMore = more || moreErrors;

  // An emptied seo object goes away, so switching something on and off again leaves the fields as they were.
  function setSeo(next: Record<string, unknown>) {
    const { seo: _old, ...rest } = p.fields;
    p.onFields(Object.keys(next).length > 0 ? { ...p.fields, seo: next } : rest);
  }
  function setHidden(on: boolean) {
    const { noindex: _old, ...rest } = seo;
    setSeo(on ? { ...rest, noindex: true } : rest);
  }
  const setDescription = (v: string) => {
    if (field) p.onFields({ ...p.fields, [field.name]: v });
  };
  function setTitle(v: string) {
    const { title: _old, ...rest } = seo;
    setSeo(v === "" ? rest : { ...rest, title: v });
  }
  const titleLength = lengthOf(fullTitle);
  const titleCount = titleLength > TITLE_HINT ? t("doc.seo.titleCountOver", { n: titleLength }) : t("doc.seo.titleCount", { n: titleLength });

  const props = isObject(p.schema["properties"]) ? p.schema["properties"] : {};
  const moreSchema: Schema = { ...p.schema, properties: Object.fromEntries(MORE.filter((k) => k in props).map((k) => [k, props[k]])) };

  const meta = issues > 0 && <Warning>{issues === 1 ? t("doc.seo.issueOne") : t("doc.seo.issues", { n: issues })}</Warning>;

  return (
    <Section id="seo" title={t("doc.seo")} meta={meta} state={p.state}>
      <div className={styles.snip}>
        <span className={styles.url}>{[t("doc.seo.google", { host: site.host }), ...path].join(" › ")}</span>
        <span className={styles.stitle}>{fullTitle}</span>
        <span className={styles.sdesc}>{cutText(description.trim() || generated, HINT)}</span>
      </div>
      <div className={styles.soc}>
        <span>{t("doc.seo.social", { host: site.host })}</span>
        <b>{text(seo["socialTitle"]).trim() || page}</b>
      </div>
      <TextField
        label={t("doc.seo.title")}
        hint={`${p.home ? t("doc.seo.titleHintHome") : t("doc.seo.titleHint")} · ${titleCount}`}
        error={p.errors["/fields/seo/title"]}
        data-pointer="/fields/seo/title"
        maxLength={200}
        placeholder={fallback}
        value={text(seo["title"])}
        disabled={p.readOnly}
        onChange={(e) => setTitle(e.target.value)}
      />
      {field && (
        <div className={styles.field}>
          <label htmlFor={descId} className={styles.lbl}>
            {t("doc.seo.description")}
          </label>
          <textarea
            id={descId}
            aria-describedby={helpId}
            data-pointer={`/fields/${field.name}`}
            className={`${control.control} ${styles.ta} ${over ? styles.warn : ""}`}
            value={description}
            placeholder={generated}
            disabled={p.readOnly}
            onChange={(e) => setDescription(e.target.value)}
          />
          <div className={styles.fmeta}>
            <span id={helpId} className={styles.help}>
              {over && (
                <>
                  {t("doc.seo.tooLong")}{" "}
                  {!p.readOnly && (
                    <button type="button" className={styles.link} onClick={() => setDescription(cutText(description, HINT, ""))}>
                      {t("doc.seo.shorten")}
                    </button>
                  )}
                </>
              )}
              {length === 0 && generated !== "" && t("doc.seo.generated")}
              {!over && length > 0 && (field.name === "description" ? t("doc.seo.descriptionHint") : t("doc.seo.descriptionHintField", { field: field.label }))}
            </span>
            <span className={`${styles.cnt} ${over ? styles.cntWarn : ""}`}>{over ? t("doc.seo.countOver", { n: length }) : t("doc.seo.count", { n: length })}</span>
          </div>
        </div>
      )}
      <div className={styles.hide}>
        <Switch className={styles.hideSwitch} label={t("doc.seo.hide")} checked={seo["noindex"] === true} disabled={p.readOnly} onChange={setHidden} />
        <span className={styles.hideState}>{seo["noindex"] === true ? t("doc.seo.on") : t("doc.seo.off")}</span>
      </div>
      <button type="button" className={styles.more} aria-expanded={showMore} onClick={() => setMore(!showMore)}>
        {showMore ? <ChevronDown size={16} aria-hidden="true" /> : <ChevronRight size={16} aria-hidden="true" />}
        {t("doc.seo.more")}
      </button>
      {showMore && <SchemaForm schema={moreSchema} value={seo} onChange={(v) => setSeo(isObject(v) ? v : {})} errors={p.errors} pointer="/fields/seo" readOnly={p.readOnly} />}
    </Section>
  );
}
