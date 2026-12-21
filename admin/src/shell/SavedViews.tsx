import { useQuery } from "@tanstack/react-query";
import { Bookmark } from "lucide-react";
import { useState } from "react";
import { Link, matchPath, useLocation, useNavigate } from "react-router";
import { pluralText } from "../content/labels";
import { fieldMatchOf, listFieldsOf } from "../content/listFields";
import { applyParams } from "../content/list/listModel";
import { paramsOf, sameParams, writeParams } from "../content/list/listParams";
import { currentParams } from "../content/list/useListState";
import { ViewName } from "../content/list/ViewName";
import { useViewCalls, useViews } from "../content/list/views";
import { entriesQuery } from "../content/useEntry";
import { t } from "../i18n/t";
import { Menu } from "../ui";
import type { Manifest } from "./context";
import styles from "./Shell.module.css";

// The Content panel's SAVED VIEWS of the type whose list is open (List "Saved views · Posts"), each with the count of
// rows it shows now; the applied one is marked while unchanged. Rename… and Delete are in each view's menu.
export function SavedViews({ manifest, site, lang }: { manifest: Manifest; site: number; lang: string }) {
  const { pathname, search } = useLocation();
  const type = matchPath("/c/:type", pathname)?.params.type ?? "";
  const collection = type ? manifest.collections[type] : undefined;
  if (!collection || collection.kind === "taxonomy") return null;
  return <Group manifest={manifest} site={site} lang={lang} type={type} search={search} />;
}

function Group({ manifest, site, lang, type, search }: { manifest: Manifest; site: number; lang: string; type: string; search: string }) {
  const collection = manifest.collections[type]!;
  const navigate = useNavigate();
  const views = useViews(site, type);
  const calls = useViewCalls(site, type);
  // The list's own request (same key): the counts follow the working language.
  const rows = useQuery(entriesQuery(site, type, lang)).data ?? [];
  const [renaming, setRenaming] = useState<number | null>(null);
  if (!views.data || views.data.length === 0) return null;

  const locales = [...new Set(rows.flatMap((e) => (e.languages ?? []).map((l) => l.locale)))];
  const ctx = { locales, fields: listFieldsOf(collection).map((f) => f.name) };
  const query = new URLSearchParams(search);
  const shown = currentParams(query, type, ctx);
  const now = new Date();
  const title = t("nav.group.savedViews", { plural: pluralText(collection) });

  async function remove(id: number) {
    await calls.remove(id);
    // The list keeps what it shows, without the name.
    if (shown.view === id) {
      const { page: _page, view: _view, ...p } = shown;
      void navigate(`/c/${type}?${writeParams(p, 1, null).toString()}`, { replace: true });
    }
  }

  return (
    <section aria-label={title} className={styles.section}>
      <h2 className={styles.sectionLabel}>{title}</h2>
      <ul className={styles.items}>
        {views.data.map((v) => {
          const p = paramsOf(v.params, ctx);
          const n = applyParams(rows, p, { now, authorOf: () => "", fieldMatch: fieldMatchOf }).filter((e) => e.status !== "missing").length;
          const on = shown.view === v.id && sameParams(shown, p);
          return (
            <li key={v.id} className={styles.itemRow}>
              <div className={styles.itemLine}>
                <Link
                  to={`/c/${type}?${writeParams(p, 1, v.id).toString()}`}
                  aria-current={on ? "page" : undefined}
                  className={`${styles.item} ${on ? styles.active : ""}`}
                >
                  <span className={styles.itemIcon}>
                    <Bookmark size={16} aria-hidden="true" />
                  </span>
                  <span className={styles.viewName}>{v.name}</span>
                  <span className={styles.viewCount}>{n}</span>
                </Link>
                <Menu
                  label={t("views.actionsFor", { name: v.name })}
                  items={[
                    { id: "rename", label: t("views.rename"), onSelect: () => setRenaming(v.id) },
                    { id: "delete", label: t("views.delete"), danger: true, onSelect: () => void remove(v.id) },
                  ]}
                />
              </div>
              {renaming === v.id && <ViewName start={v.name} onSave={async (name) => void (await calls.update(v.id, { name }))} onDone={() => setRenaming(null)} />}
            </li>
          );
        })}
      </ul>
    </section>
  );
}
