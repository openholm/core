import { t } from "../i18n/t";
import { formatDateTime } from "../content/format";
import { blockData, blockId, blockThemes, blockType, isObject } from "../content/draft";
import type { BlockDef, UnavailableDef, UnsupportedDef } from "../content/draft";
import { textKindOf } from "../content/canvas/convert";
import { Button, InlineAlert, Skeleton } from "../ui";
import { authorName, blockAvailability, revisionName, useRevision } from "./api";
import type { BlockRestoreTarget, Revision } from "./api";
import { display, titleCase } from "./diff";
import styles from "./history.module.css";
import { useThemeName } from "./themeName";

export interface RevisionViewProps {
  site: number;
  type: string;
  entryId: string;
  summary: Revision;
  defs: Record<string, BlockDef>;
  unavailable?: Record<string, UnavailableDef>;
  unsupported?: Record<string, UnsupportedDef>;
  live: boolean;
  // What the open revision can be compared with, when there is something: the live version or the current draft.
  compareLabel?: string;
  onCompare?: () => void;
  // Missing when the user cannot edit the entry.
  onRestore?: () => void;
  onRestoreBlock?: (target: BlockRestoreTarget) => void;
  restoringBlockKey?: string | null;
}

// A version or checkpoint opened read-only.
export function RevisionView({
  site,
  type,
  entryId,
  summary,
  defs,
  unavailable,
  unsupported,
  live,
  compareLabel,
  onCompare,
  onRestore,
  onRestoreBlock,
  restoringBlockKey = null,
}: RevisionViewProps) {
  const query = useRevision(site, type, entryId, summary.id);
  const isVersion = summary.kind === "version";
  const author = authorName(summary);
  const meta = [
    t("history.view.readOnly"),
    t(isVersion ? "history.view.published" : "history.view.autosaved", { date: formatDateTime(summary.createdAt) }) + (author ? t("history.view.by", { name: author }) : ""),
    ...(isVersion ? [live ? t("history.live") : t("history.view.notLive")] : []),
  ].join(" · ");
  const data = query.data;

  return (
    <section className={styles.viewer} aria-labelledby="history-viewer-title">
      <header className={styles.viewerHead}>
        <div>
          <h2 id="history-viewer-title" className={styles.viewerTitle}>
            {t("history.view.title", { name: revisionName(summary) })}
          </h2>
          <p className={styles.meta}>{meta}</p>
        </div>
        <div className={styles.viewerActions}>
          {compareLabel && onCompare && (
            <Button size="sm" onClick={onCompare}>
              {compareLabel}
            </Button>
          )}
          {onRestore && (
            <Button size="sm" variant="primary" onClick={onRestore}>
              {isVersion ? t("history.restore.version", { n: summary.n }) : t("history.restore.checkpoint")}
            </Button>
          )}
        </div>
      </header>
      {query.isError && <InlineAlert tone="error" action={<Button size="sm" onClick={() => void query.refetch()}>{t("common.retry")}</Button>}>{t("history.view.loadFailed")}</InlineAlert>}
      {query.isPending && (
        <div role="status" aria-label={t("ui.loading")} className={styles.stack}>
          <Skeleton height={20} width="40%" />
          <Skeleton height={80} />
        </div>
      )}
      {data && (
        <div className={styles.stack}>
          <dl className={styles.props}>
            <dt>{t("history.view.address")}</dt>
            <dd>/{data.slug}</dd>
          </dl>
          <FieldList fields={data.fields} />
          <h3 className={styles.sectionTitle}>{t("history.view.blocks")}</h3>
          {Array.isArray(data.blocks) && data.blocks.length > 0 ? (
            data.blocks.map((block, i) => {
              const id = blockId(block);
              const avail = blockAvailability(blockType(block) ?? "", defs, unavailable, unsupported);
              const key = `rev:${summary.id}:${id ?? `#${i}`}:${i}`;
              const reasonId = `block-reason-${summary.id}-${i}`;
              return (
                <article key={key} className={avail.supported ? styles.blockCard : `${styles.blockCard} ${styles.blockCard_locked}`}>
                  <header className={styles.blockHead}>
                    <span className={styles.blockName}>{avail.label}</span>
                    {!avail.supported && <span className={`${styles.badge} ${styles.badge_locked}`}>{t("history.restoreBlock.unavailable")}</span>}
                  </header>
                  {onRestoreBlock && (
                    <div className={styles.blockAction}>
                      <Button
                        size="sm"
                        loading={restoringBlockKey === key}
                        disabled={!avail.supported || (restoringBlockKey !== null && restoringBlockKey !== key)}
                        aria-describedby={!avail.supported && avail.reason ? reasonId : undefined}
                        onClick={() => onRestoreBlock({ revision: summary.id, blockId: id, blockIndex: i, label: avail.label, key })}
                      >
                        {t("history.restoreBlock.action")}
                      </Button>
                    </div>
                  )}
                  <div className={styles.blockBody}>
                    {!avail.supported && avail.reason && (
                      <p id={reasonId} className={styles.reason}>
                        {avail.reason}
                      </p>
                    )}
                    <BlockContent block={block} defs={defs} />
                    <ThemeTexts block={block} />
                  </div>
                </article>
              );
            })
          ) : (
            <p className={styles.meta}>{t("history.view.noBlocks")}</p>
          )}
        </div>
      )}
    </section>
  );
}

function FieldList({ fields }: { fields: unknown }) {
  const entries = isObject(fields) ? Object.entries(fields) : [];
  if (entries.length === 0) return null;
  return (
    <dl className={styles.props}>
      {entries.map(([key, value]) => (
        <div key={key} className={styles.propRow}>
          <dt>{titleCase(key)}</dt>
          <dd>{display(value) || <span className={styles.muted}>{t("history.compare.notSet")}</span>}</dd>
        </div>
      ))}
    </dl>
  );
}

// A block's texts for single themes, below it.
function ThemeTexts({ block }: { block: unknown }) {
  const themeName = useThemeName();
  const rows = Object.entries(blockThemes(block) ?? {}).flatMap(([theme, texts]) => Object.entries(texts).map(([key, value]) => ({ theme, key, value })));
  if (rows.length === 0) return null;
  return (
    <dl className={styles.props}>
      {rows.map((r) => (
        <div key={`${r.theme}/${r.key}`} className={styles.propRow}>
          <dt>{`${titleCase(r.key)} · ${t("translate.onlyIn", { theme: themeName(r.theme) })}`}</dt>
          <dd>{r.value}</dd>
        </div>
      ))}
    </dl>
  );
}

function BlockContent({ block, defs }: { block: unknown; defs: Record<string, BlockDef> }) {
  const type = blockType(block) ?? "";
  const data = blockData(block);
  const kind = textKindOf(type, defs);
  const props = isObject(data) ? data : {};
  if (kind === "paragraph") return <p className={styles.prose}>{display(props["spans"])}</p>;
  if (kind === "heading") return <h3 className={styles.proseHeading}>{display(props["spans"])}</h3>;
  if (kind === "quote") {
    return (
      <blockquote className={styles.quote}>
        {display(props["spans"])}
        {typeof props["attribution"] === "string" && props["attribution"] !== "" && <footer>{props["attribution"]}</footer>}
      </blockquote>
    );
  }
  if (kind === "code") {
    return (
      <pre className={styles.code}>
        <code>{display(props["text"])}</code>
      </pre>
    );
  }
  const rows = Object.entries(props);
  if (rows.length === 0) return null;
  return (
    <dl className={styles.props}>
      {rows.map(([key, value]) => (
        <div key={key} className={styles.propRow}>
          <dt>{titleCase(key)}</dt>
          <dd>{display(value)}</dd>
        </div>
      ))}
    </dl>
  );
}
