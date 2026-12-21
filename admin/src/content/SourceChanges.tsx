import { X } from "lucide-react";
import { useMemo } from "react";
import { useHistory, useRevision } from "../history/api";
import { Result } from "../history/Compare";
import type { Comparable } from "../history/diff";
import { compareEntries } from "../history/diff";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { IconButton, InlineAlert, Skeleton } from "../ui";
import type { BlockDef } from "./draft";
import styles from "./SourceChanges.module.css";
import type { Lag } from "./useLanguages";

// Nothing: the left side when the translation was made before the source was ever published.
const NOTHING: Comparable = { slug: "", fields: {}, blocks: [] };

export interface SourceChangesProps {
  type: string;
  lag: Lag;
  onClose: () => void;
}

// Review changes: the version compare of the source between the version the translation matches and its live
// version, in a panel beside the translation's canvas.
export function SourceChanges({ type, lag, onClose }: SourceChangesProps) {
  const { site, manifest } = useShell();
  const defs = manifest.collections[type]?.blocks as Record<string, BlockDef>;
  const history = useHistory(site.id, type, lag.sourceId);
  const idOf = (n: number) => history.data?.find((r) => r.kind === "version" && r.n === n)?.id ?? null;
  const a = useRevision(site.id, type, lag.sourceId, lag.from > 0 ? idOf(lag.from) : null);
  const b = useRevision(site.id, type, lag.sourceId, idOf(lag.to));
  const left = lag.from > 0 ? a.data : NOTHING;
  const right = b.data;
  const result = useMemo(() => (left && right ? compareEntries(left, right, defs) : undefined), [left, right, defs]);
  const lost = history.isSuccess && ((lag.from > 0 && idOf(lag.from) === null) || idOf(lag.to) === null);
  const failed = history.isError || a.isError || b.isError || lost;
  const title = t("lang.changes.title", { source: lag.source });
  const range = t("lang.changes.range", { a: lag.from, b: lag.to });

  return (
    <aside className={styles.panel} aria-label={title}>
      <header className={styles.head}>
        <span className={styles.title}>{title}</span>
        <span className={styles.range}>{range}</span>
        <IconButton label={t("ui.close")} icon={<X size={16} />} onClick={onClose} />
      </header>
      <div className={styles.body}>
        {failed && <InlineAlert tone="error">{t("history.compare.loadFailed")}</InlineAlert>}
        {!failed && !result && (
          <div role="status" aria-label={t("ui.loading")} className={styles.stack}>
            <Skeleton height={24} width="40%" />
            <Skeleton height={96} />
          </div>
        )}
        {result && <Result result={result} layout="inline" hideSame nameA={`v${lag.from}`} nameB={`v${lag.to}`} />}
      </div>
    </aside>
  );
}
