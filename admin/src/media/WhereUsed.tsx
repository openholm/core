import { useQueryClient } from "@tanstack/react-query";
import { ArrowUpRight, CircleAlert, CircleCheck, Info, Lock, TriangleAlert } from "lucide-react";
import type { RefObject } from "react";
import { useId, useState } from "react";
import { Link } from "react-router";
import { ApiError } from "../api/errors";
import { formatTime } from "../content/format";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, Skeleton, StatusPill } from "../ui";
import { AltRow } from "./AltRow";
import type { MediaItem } from "./api";
import { isPicture } from "./api";
import type { MediaUse } from "./drawerApi";
import { setUseAlt, usesKey, useUses } from "./drawerApi";
import type { DocUses } from "./drawerFormat";
import { capital, docsOf, hasAlt, languageName, liveWithoutAlt, missingOf, whereOf } from "./drawerFormat";
import { refreshLibrary } from "./libraryApi";
import { useTrackSave } from "./saveTracker";
import styles from "./drawer.module.css";

// What happened to the last save of a use's text.
type RowState = { state: "saving" } | { state: "saved"; at: string } | { state: "conflict" } | { state: "failed" };

const keyOf = (u: Pick<MediaUse, "type" | "entry" | "path">) => `${u.type}|${u.entry}|${u.path}`;

export interface WhereUsedProps {
  site: number;
  item: MediaItem;
  // The site's languages in order.
  locales: string[];
  // "alt text", "link text", "description".
  word: string;
  // media.upload: the uses' texts may be set (each page's own edit right decides too).
  canUpload: boolean;
  headingRef: RefObject<HTMLHeadingElement | null>;
  onSaved: () => void;
  onOpenFile: (pid: string) => void;
}

// Where used: the documents that use the file, each with its text per language, saved into the draft of that
// language's entry with the version it was loaded at.
export function WhereUsed({ site, item, locales, word, canUpload, headingRef, onSaved, onOpenFile }: WhereUsedProps) {
  const uses = useUses(site, item.pid);
  const client = useQueryClient();
  const { manifest } = useShell();
  const [rows, setRows] = useState<Record<string, RowState>>({});
  const [resets, setResets] = useState<Record<string, number>>({});
  const track = useTrackSave();
  const list = uses.data ?? [];
  const docs = docsOf(list, locales);
  const missing = missingOf(list, locales);
  const anyText = list.some(hasAlt);
  const setRow = (k: string, s: RowState | undefined) =>
    setRows((r) => {
      const next = { ...r };
      if (s) next[k] = s;
      else delete next[k];
      return next;
    });

  const canEdit = (u: MediaUse) => {
    const perms = manifest.collections[u.type]?.perms;
    return canUpload && hasAlt(u) && !!perms && (perms.edit || perms.editOwn);
  };

  // Resolves true once saved.
  async function save(u: MediaUse, alt: string): Promise<boolean> {
    const k = keyOf(u);
    setRow(k, { state: "saving" });
    // The entry's newest version: another use of the same page may have been saved meanwhile.
    const now = client.getQueryData<MediaUse[]>(usesKey(site, item.pid))?.find((x) => keyOf(x) === k) ?? u;
    try {
      const out = await setUseAlt(site, item.pid, { type: u.type, entry: u.entry, path: u.path, alt, version: now.version });
      client.setQueryData<MediaUse[]>(usesKey(site, item.pid), (old) =>
        old?.map((x) =>
          x.type !== out.type || x.entry !== out.entry ? x : x.path === out.path ? out : { ...x, version: out.version, status: out.status, changed: out.changed },
        ),
      );
      setRow(k, { state: "saved", at: formatTime(new Date()) });
      onSaved();
      void refreshLibrary(client, site);
      return true;
    } catch (err) {
      setRow(k, { state: err instanceof ApiError && err.status === 409 ? "conflict" : "failed" });
      return false;
    }
  }

  // "reload": the page's own text comes back and what was refused is dropped.
  function reload(u: MediaUse) {
    const k = keyOf(u);
    setRow(k, undefined);
    setResets((r) => ({ ...r, [k]: (r[k] ?? 0) + 1 }));
    void client.invalidateQueries({ queryKey: usesKey(site, item.pid) });
  }

  function note(u: MediaUse) {
    const r = rows[keyOf(u)];
    if (r?.state === "saved") {
      return (
        <p className={styles.note}>
          <Info size={12} aria-hidden="true" />
          <span>{t("media.file.altSaved", { time: r.at })}</span>
        </p>
      );
    }
    if (r?.state === "conflict") {
      return (
        <p className={`${styles.note} ${styles.noteError}`}>
          <CircleAlert size={12} aria-hidden="true" />
          <span>{t("media.file.altChanged")}</span>
          <button type="button" className={styles.inlineLink} onClick={() => reload(u)}>
            {t("media.file.altReload")}
          </button>
        </p>
      );
    }
    if (r?.state === "failed") {
      return (
        <p className={`${styles.note} ${styles.noteError}`}>
          <CircleAlert size={12} aria-hidden="true" />
          <span>{t("media.file.altFailed")}</span>
        </p>
      );
    }
    if (liveWithoutAlt(u, item.kind)) {
      return (
        <p className={`${styles.note} ${styles.noteWarn}`}>
          <TriangleAlert size={12} aria-hidden="true" />
          <span>{t("media.file.liveWithoutAlt", { locale: u.locale })}</span>
        </p>
      );
    }
    return null;
  }

  function altRowOf(d: DocUses, u: MediaUse) {
    const twice = d.uses.filter((x) => hasAlt(x) && x.locale === u.locale).length > 1;
    const label = [capital(word), u.locale, ...(twice ? [u.field] : [])].join(" · ");
    const editable = canEdit(u);
    const placeholder = isPicture(item.kind) ? t("media.file.altPlaceholder", { language: languageName(u.locale) }) : t("media.file.notSet");
    return (
      <AltRow
        key={keyOf(u)}
        label={u.locale}
        dot={u.alt.trim() !== "" ? "full" : "none"}
        inputLabel={label}
        value={u.alt}
        placeholder={editable ? placeholder : t("media.file.notSet")}
        readOnly={!editable}
        reset={resets[keyOf(u)]}
        onCommit={(text) => track(save(u, text))}
      >
        {note(u)}
      </AltRow>
    );
  }

  const settings = list.filter((u) => u.owner === "setting");
  const posters = list.filter((u) => u.owner === "poster");
  const restricted = list.filter((u) => u.restricted).length;
  const help = t(item.kind === "pdf" ? "media.file.whereHelp.pdf" : item.kind === "video" ? "media.file.whereHelp.video" : "media.file.whereHelp.image");
  const heading = t("media.file.where", { word });
  const headingId = useId();

  let body;
  if (uses.isPending) {
    body = <Skeleton shape="block" height={64} />;
  } else if (uses.isError) {
    body = (
      <p className={`${styles.note} ${styles.noteError}`}>
        <CircleAlert size={12} aria-hidden="true" />
        <span>{t("media.file.whereFailed")}</span>
        <Button size="sm" variant="ghost" onClick={() => void uses.refetch()}>
          {t("media.lib.error.retry")}
        </Button>
      </p>
    );
  } else if (list.length === 0) {
    body = <p className={styles.help}>{t("media.file.notUsed", { word })}</p>;
  } else {
    body = (
      <>
        {docs.map((d) => (
          <div key={d.key} role="group" aria-label={d.title} className={styles.useBox}>
            <div className={styles.useHead}>
              <div className={styles.useText}>
                <div className={styles.useTitle}>{d.title}</div>
                <div className={styles.useWhere}>
                  <StatusPill size="sm" status={d.status} />
                  <span>{whereOf(d)}</span>
                </div>
              </div>
              {(!d.trashed || manifest.collections[d.type]?.perms.delete) && (
                <Link className={styles.open} to={d.route}>
                  {t("media.file.open")}
                  <ArrowUpRight size={14} aria-hidden="true" />
                </Link>
              )}
            </div>
            {d.uses.filter(hasAlt).map((u) => altRowOf(d, u))}
          </div>
        ))}
        {settings.map((u) => (
          <div key={u.path} className={`${styles.useBox} ${styles.useHead}`}>
            <div className={styles.useTitle}>{t("media.file.settingsUse", { field: capital(u.field.replace(/[-_]+/g, " ")) })}</div>
            <Link className={styles.open} to={`/settings/site/${u.doc}`}>
              {t("media.file.open")}
              <ArrowUpRight size={14} aria-hidden="true" />
            </Link>
          </div>
        ))}
        {posters.map((u) => (
          <div key={u.doc} className={`${styles.useBox} ${styles.useHead}`}>
            <div className={styles.useTitle}>{t("media.file.posterUse", { name: u.title })}</div>
            <button type="button" className={styles.open} onClick={() => onOpenFile(u.doc)}>
              {t("media.file.open")}
              <ArrowUpRight size={14} aria-hidden="true" />
            </button>
          </div>
        ))}
        {restricted > 0 && (
          <div className={`${styles.useBox} ${styles.useHead} ${styles.useMuted}`}>
            <Lock size={14} aria-hidden="true" />
            <span>{restricted === 1 ? t("media.file.restrictedOne") : t("media.file.restricted", { n: restricted })}</span>
          </div>
        )}
      </>
    );
  }

  return (
    <section className={styles.sec} aria-labelledby={headingId}>
      <div className={styles.secHead}>
        <h3 id={headingId} ref={headingRef} tabIndex={-1} className={styles.secTitle}>
          {heading}
        </h3>
        {anyText &&
          (missing.n > 0 ? (
            <span className={`${styles.sem} ${styles.semWarn}`}>
              <TriangleAlert size={12} aria-hidden="true" />
              {t(missing.n === 1 ? "media.file.missingOne" : "media.file.missing", { n: missing.n, locales: missing.locales.join(", ") })}
            </span>
          ) : (
            <span className={`${styles.sem} ${styles.semOk}`}>
              <CircleCheck size={12} aria-hidden="true" />
              {t("media.file.filled")}
            </span>
          ))}
      </div>
      <p className={styles.help}>{help}</p>
      {!canUpload && list.some(hasAlt) && <p className={styles.readOnly}>{t("media.field.readOnly")}</p>}
      {body}
    </section>
  );
}
