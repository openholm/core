import { Link } from "react-router";
import { ApiError } from "../api/errors";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { InlineAlert, Modal, Button } from "../ui";
import { Section } from "./DocPanel";
import type { DocUse } from "./globals";
import { useGlobalUses } from "./globals";
import styles from "./UsedOn.module.css";
import type { PanelState } from "./usePanel";

// How many pages show a global block: its uses, each restricted one counted on its own (its document is not told).
export function pageCount(uses: DocUse[]): number {
  const docs = new Set<string>();
  let restricted = 0;
  for (const u of uses) {
    if (u.restricted || u.doc === "") restricted++;
    else docs.add(`${u.type}:${u.doc}`);
  }
  return docs.size + restricted;
}

// The pages of a 409 in_use (a global block a page shows cannot go to the trash); undefined for any other error.
export function inUsePages(err: unknown): DocUse[] | undefined {
  if (!(err instanceof ApiError) || err.status !== 409 || err.code !== "in_use") return undefined;
  const pages = (err.problem as { pages?: DocUse[] } | undefined)?.pages;
  return Array.isArray(pages) ? pages : [];
}

// The entries that show a global block, each a link to its editor (one the person may not open says so).
export function UsesList({ uses }: { uses: DocUse[] }) {
  return (
    <ul className={styles.list}>
      {uses.map((u, i) => (
        <li key={`${u.type}:${u.id}:${i}`} className={styles.item}>
          {u.restricted || u.id === "" ? (
            <span className={styles.restricted}>
              {t("doc.usedOn.restricted")} · {u.locale}
            </span>
          ) : (
            <Link to={`/c/${u.type}/${u.id}`} className={styles.link}>
              <span className={styles.title}>{u.title}</span>
              <span className={styles.meta}>
                {u.locale} · {u.live ? t("doc.usedOn.live") : t("doc.usedOn.draft")}
              </span>
            </Link>
          )}
        </li>
      ))}
    </ul>
  );
}

// The global block editor's "Used on" section: the pages that show it.
export function UsedOnPanel({ doc, state }: { doc: string; state: PanelState }) {
  const { site } = useShell();
  const uses = useGlobalUses(site.id, doc);
  const n = uses.data ? pageCount(uses.data) : undefined;
  return (
    <Section id="usedon" title={t("doc.usedOn")} meta={n !== undefined && <span className={styles.count}>{n}</span>} state={state}>
      {uses.isError && <InlineAlert tone="error">{t("doc.usedOn.loadFailed")}</InlineAlert>}
      {uses.data && (uses.data.length === 0 ? <p className={styles.none}>{t("doc.usedOn.none")}</p> : <UsesList uses={uses.data} />)}
    </Section>
  );
}

// A trash refused because pages show the global block: which pages.
export function InUseDialog({ pages, onClose }: { pages: DocUse[]; onClose: () => void }) {
  return (
    <Modal
      open
      title={t("globals.inUseTitle")}
      onClose={onClose}
      footer={
        <Button variant="primary" onClick={onClose}>
          {t("ui.close")}
        </Button>
      }
    >
      <p className={styles.body}>{t("globals.inUseBody")}</p>
      <UsesList uses={pages} />
    </Modal>
  );
}
