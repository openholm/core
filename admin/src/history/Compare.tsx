import { useMemo, useState } from "react";
import { formatDateTime } from "../content/format";
import { blockId } from "../content/draft";
import type { BlockDef, UnavailableDef, UnsupportedDef } from "../content/draft";
import type { Entry } from "../content/useEntry";
import { t } from "../i18n/t";
import { Button, Checkbox, InlineAlert, Segmented, Select, Skeleton } from "../ui";
import { blockAvailability, count, liveVersion, sortRevisions, useRevision } from "./api";
import type { BlockRestoreTarget, Revision } from "./api";
import { changedCount, compareEntries, titleCase } from "./diff";
import type { BlockChange, Comparable, PropChange, WordPart } from "./diff";
import styles from "./history.module.css";
import { useThemeName } from "./themeName";

export const DRAFT = "draft";

export interface CompareProps {
  site: number;
  type: string;
  entry: Entry;
  revisions: Revision[];
  defs: Record<string, BlockDef>;
  unavailable?: Record<string, UnavailableDef>;
  unsupported?: Record<string, UnsupportedDef>;
  // Each is a revision id as text, or DRAFT.
  a: string;
  b: string;
  onPick: (a: string, b: string) => void;
  // Missing when the user cannot edit the entry.
  onRestore?: (revision: Revision) => void;
  onRestoreBlock?: (target: BlockRestoreTarget) => void;
  restoringBlockKey?: string | null;
}

export type Layout = "side" | "inline";

interface RestoreFrom {
  revision: number;
  label: string;
  // When comparing against the current draft, unchanged/moved-only blocks are already identical in the draft.
  skipSame: boolean;
  sourceBlocks: unknown[];
  onRestore: (target: BlockRestoreTarget) => void;
  busyKey: string | null;
}

// A/B comparison of two versions, checkpoints or the current draft, done here from the two fetched revisions.
export function Compare({
  site,
  type,
  entry,
  revisions,
  defs,
  unavailable,
  unsupported,
  a,
  b,
  onPick,
  onRestore,
  onRestoreBlock,
  restoringBlockKey = null,
}: CompareProps) {
  const [layout, setLayout] = useState<Layout>("side");
  const [hideSame, setHideSame] = useState(true);
  const live = liveVersion(entry);
  const sorted = useMemo(() => sortRevisions(revisions), [revisions]);

  const idOf = (s: string) => (s === DRAFT ? null : Number(s));
  const qa = useRevision(site, type, entry.id, idOf(a));
  const qb = useRevision(site, type, entry.id, idOf(b));
  const left: Comparable | undefined = a === DRAFT ? entry : qa.data;
  const right: Comparable | undefined = b === DRAFT ? entry : qb.data;
  const failed = qa.isError || qb.isError;
  const result = useMemo(() => (left && right ? compareEntries(left, right, defs) : undefined), [left, right, defs]);

  const labelOf = (s: string) => {
    if (s === DRAFT) return t("history.compare.draft");
    const r = revisions.find((x) => String(x.id) === s);
    if (!r) return s;
    if (r.kind === "checkpoint") return t("history.compare.checkpoint", { date: formatDateTime(r.createdAt) });
    return t(r.n === live ? "history.compare.versionLive" : "history.compare.version", { n: r.n, date: formatDateTime(r.createdAt) });
  };
  const options = [{ value: DRAFT, label: t("history.compare.draft") }, ...sorted.map((r) => ({ value: String(r.id), label: labelOf(String(r.id)) }))];
  const restorable = a === DRAFT ? undefined : revisions.find((r) => String(r.id) === a);
  const restoreFrom: RestoreFrom | undefined =
    restorable && onRestoreBlock && left
      ? {
          revision: restorable.id,
          label:
            restorable.kind === "version"
              ? t("history.restoreBlock.fromVersion", { n: restorable.n })
              : t("history.restoreBlock.fromCheckpoint"),
          skipSame: b === DRAFT,
          sourceBlocks: Array.isArray(left.blocks) ? left.blocks : [],
          onRestore: onRestoreBlock,
          busyKey: restoringBlockKey,
        }
      : undefined;

  return (
    <div className={styles.compare}>
      <div className={styles.toolbar}>
        <Select label={t("history.compare.a")} options={options} value={a} onChange={(v) => v && onPick(v, b)} required />
        <Select label={t("history.compare.b")} options={options} value={b} onChange={(v) => v && onPick(a, v)} required />
        <Segmented
          label={t("history.compare.layout")}
          value={layout}
          onChange={(v) => setLayout(v as Layout)}
          options={[
            { value: "side", label: t("history.compare.sideBySide") },
            { value: "inline", label: t("history.compare.inline") },
          ]}
        />
        <Checkbox label={t("history.compare.hide")} checked={hideSame} onChange={setHideSame} />
        {restorable && onRestore && (
          <Button variant="primary" onClick={() => onRestore(restorable)}>
            {restorable.kind === "version" ? t("history.restore.version", { n: restorable.n }) : t("history.restore.checkpoint")}
          </Button>
        )}
      </div>
      {failed && <InlineAlert tone="error">{t("history.compare.loadFailed")}</InlineAlert>}
      {!failed && !result && (
        <div role="status" aria-label={t("ui.loading")} className={styles.stack}>
          <Skeleton height={24} width="30%" />
          <Skeleton height={120} />
        </div>
      )}
      {result && (
        <Result
          result={result}
          layout={layout}
          hideSame={hideSame}
          nameA={labelOf(a)}
          nameB={labelOf(b)}
          defs={defs}
          unavailable={unavailable}
          unsupported={unsupported}
          restoreFrom={restoreFrom}
        />
      )}
    </div>
  );
}

function fieldLabel(key: string): string {
  return key === "slug" ? t("history.field.slug") : titleCase(key);
}

// The changes of a comparison; Review changes of a translation shows them too (without restoreFrom).
export function Result({
  result,
  layout,
  hideSame,
  nameA,
  nameB,
  defs,
  unavailable,
  unsupported,
  restoreFrom,
}: {
  result: ReturnType<typeof compareEntries>;
  layout: Layout;
  hideSame: boolean;
  nameA: string;
  nameB: string;
  defs?: Record<string, BlockDef>;
  unavailable?: Record<string, UnavailableDef>;
  unsupported?: Record<string, UnsupportedDef>;
  restoreFrom?: RestoreFrom;
}) {
  const { fields, blocks } = result;
  const fieldsChanged = changedCount(fields);
  const blocksChanged = changedCount(blocks);
  const shownFields = hideSame ? fields.filter((f) => f.kind !== "same") : fields;
  const hiddenFields = hideSame ? fields.filter((f) => f.kind === "same") : [];
  const shownBlocks = hideSame ? blocks.filter((c) => c.kind !== "same") : blocks;
  const hiddenBlocks = hideSame ? blocks.filter((c) => c.kind === "same") : [];

  return (
    <>
      {fieldsChanged + blocksChanged === 0 && <InlineAlert tone="info">{t("history.compare.none")}</InlineAlert>}
      {layout === "side" && (
        <div className={`${styles.sides} ${styles.sidesHead}`} aria-hidden="true">
          <span>{nameA}</span>
          <span>{nameB}</span>
        </div>
      )}
      <section className={styles.stack} aria-label={t("history.view.fields")}>
        <h3 className={styles.sectionTitle}>{t("history.compare.fields", { k: fieldsChanged })}</h3>
        {shownFields.map((f, i) => (
          <article key={`${f.key}:${i}`} className={styles.change}>
            <header className={styles.changeHead}>
              <span className={styles.changeName}>{fieldLabel(f.key)}</span>
              <Badge kind={f.kind} />
            </header>
            <PropDiff prop={f} layout={layout} />
          </article>
        ))}
        {hiddenFields.length > 0 && <p className={styles.meta}>{count("history.compare.fieldsSame", hiddenFields.length, { names: hiddenFields.map((f) => fieldLabel(f.key)).join(", ") })}</p>}
      </section>
      <section className={styles.stack} aria-label={t("history.view.blocks")}>
        <h3 className={styles.sectionTitle}>{t("history.compare.blocks", { k: blocksChanged })}</h3>
        {shownBlocks.map((c) => (
          <BlockDiff
            key={c.id}
            change={c}
            layout={layout}
            hideSame={hideSame}
            defs={defs}
            unavailable={unavailable}
            unsupported={unsupported}
            restoreFrom={restoreFrom}
          />
        ))}
        {hiddenBlocks.length > 0 && <p className={styles.meta}>{count("history.compare.blocksSame", hiddenBlocks.length, { names: [...new Set(hiddenBlocks.map((c) => c.label))].join(", ") })}</p>}
      </section>
      <p className={styles.meta}>{t("history.compare.legend")}</p>
    </>
  );
}

function Badge({ kind }: { kind: PropChange["kind"] | BlockChange["kind"] }) {
  return <span className={`${styles.badge} ${styles[`badge_${kind}`]}`}>{t(kind === "same" ? "history.compare.same" : `history.kind.${kind}`)}</span>;
}

function BlockDiff({
  change,
  layout,
  hideSame,
  defs,
  unavailable,
  unsupported,
  restoreFrom,
}: {
  change: BlockChange;
  layout: Layout;
  hideSame: boolean;
  defs?: Record<string, BlockDef>;
  unavailable?: Record<string, UnavailableDef>;
  unsupported?: Record<string, UnsupportedDef>;
  restoreFrom?: RestoreFrom;
}) {
  const themeName = useThemeName();
  const props = hideSame && change.kind === "edited" ? change.props.filter((p) => p.kind !== "same") : change.props;
  const avail = defs ? blockAvailability(change.type, defs, unavailable, unsupported) : { supported: true, label: change.label };
  const label = avail.label || change.label;
  const canRestore = Boolean(restoreFrom) && change.from >= 0 && !(restoreFrom!.skipSame && (change.kind === "same" || change.kind === "moved"));
  const locked = canRestore && !avail.supported;
  const key = restoreFrom ? `cmp:${restoreFrom.revision}:${change.id}:${change.from}` : "";
  const reasonId = `cmp-reason-${change.id}`;

  const body = (
    <>
      {locked && avail.reason && (
        <p id={reasonId} className={styles.reason}>
          {avail.reason}
        </p>
      )}
      {change.moved && <p className={styles.meta}>{t("history.compare.movedTo", { from: change.from + 1, to: change.to + 1 })}</p>}
      {change.kind !== "moved" &&
        props.map((p) => (
          <div key={`${p.theme ?? ""}/${p.key}`} className={styles.prop}>
            {p.theme !== undefined ? (
              <span className={styles.propName}>{`${titleCase(p.key)} · ${t("translate.onlyIn", { theme: themeName(p.theme) })}`}</span>
            ) : (
              p.key !== "spans" && p.key !== "data" && <span className={styles.propName}>{titleCase(p.key)}</span>
            )}
            <PropDiff prop={p} layout={layout} />
          </div>
        ))}
    </>
  );

  if (!canRestore || !restoreFrom) {
    return (
      <article className={styles.change}>
        <header className={styles.changeHead}>
          <span className={styles.changeName}>{label}</span>
          <Badge kind={change.kind} />
          {change.moved && change.kind === "edited" && <Badge kind="moved" />}
        </header>
        {body}
      </article>
    );
  }

  const realId = blockId(restoreFrom.sourceBlocks[change.from]);
  return (
    <article className={locked ? `${styles.blockCard} ${styles.blockCard_locked}` : styles.blockCard}>
      <header className={styles.blockHead}>
        <span className={styles.changeName}>{label}</span>
        <Badge kind={change.kind} />
        {change.moved && change.kind === "edited" && <Badge kind="moved" />}
        {locked && <span className={`${styles.badge} ${styles.badge_locked}`}>{t("history.restoreBlock.unavailable")}</span>}
      </header>
      <div className={styles.blockAction}>
        <Button
          size="sm"
          loading={restoreFrom.busyKey === key}
          disabled={!avail.supported || (restoreFrom.busyKey !== null && restoreFrom.busyKey !== key)}
          aria-describedby={locked && avail.reason ? reasonId : undefined}
          onClick={() =>
            restoreFrom.onRestore({
              revision: restoreFrom.revision,
              blockId: realId,
              blockIndex: change.from,
              label,
              key,
            })
          }
        >
          {restoreFrom.label}
        </Button>
      </div>
      <div className={styles.blockBody}>{body}</div>
    </article>
  );
}

function Words({ parts, drop }: { parts: WordPart[]; drop?: "ins" | "del" }) {
  return (
    <>
      {parts
        .filter((p) => p.kind !== drop)
        .map((p, i) => (p.kind === "ins" ? <ins key={i}>{p.text}</ins> : p.kind === "del" ? <del key={i}>{p.text}</del> : <span key={i}>{p.text}</span>))}
    </>
  );
}

// The two sides of one value: removed words on the left, added words on the right, or both in one line.
function PropDiff({ prop, layout }: { prop: PropChange; layout: Layout }) {
  const formatOnly = prop.kind === "edited" && prop.parts.every((p) => p.kind === "same");
  const notSet = <span className={styles.muted}>{t("history.compare.notSet")}</span>;
  if (layout === "inline") {
    return (
      <p className={styles.text}>
        {prop.parts.length === 0 || (prop.a === "" && prop.b === "") ? notSet : <Words parts={prop.parts} />}
        {formatOnly && <span className={styles.muted}> · {t("history.compare.format")}</span>}
      </p>
    );
  }
  return (
    <div className={styles.sides}>
      <p className={styles.text}>{prop.kind === "added" || prop.a === "" ? notSet : <Words parts={prop.parts} drop="ins" />}</p>
      <p className={styles.text}>
        {prop.kind === "removed" || prop.b === "" ? notSet : <Words parts={prop.parts} drop="del" />}
        {formatOnly && <span className={styles.muted}> · {t("history.compare.format")}</span>}
      </p>
    </div>
  );
}
