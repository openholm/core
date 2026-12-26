import { ChevronDown, ChevronRight, FilePlus, GripVertical, Search, Tags } from "lucide-react";
import type { CSSProperties, DragEvent, KeyboardEvent } from "react";
import { useEffect, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import { ApiError } from "../api/errors";
import { t } from "../i18n/t";
import { NotFound } from "../shell/Placeholders";
import { useShell } from "../shell/context";
import { PhoneTitle, usePhoneFrame } from "../shell/phoneFrame";
import { Button, EmptyState, InlineAlert, Skeleton, StatusPill, useToast } from "../ui";
import table from "../ui/Table.module.css";
import { Dot, Legend, shapeOf, shapeWord } from "../content/coverage";
import list from "../content/EntryList.module.css";
import filters from "../content/list/FilterBar.module.css";
import { itemVars, labelText, pluralText } from "../content/labels";
import { pillOf } from "../content/useEntry";
import type { MoveBody, TreeTerm } from "./api";
import { moveError, useMoveTerm, useVocabularyTree, vocabOf } from "./api";
import { mayCreate } from "../content/mayCreate";
import styles from "./TermList.module.css";

// The search runs once typing rests.
const SEARCH_WAIT = 250;
const SKELETON_ROWS = 4;

type Place = "before" | "inside" | "after";
type Dir = "up" | "down" | "in" | "out";

const KEYS: Record<string, Dir> = { ArrowUp: "up", ArrowDown: "down", ArrowRight: "in", ArrowLeft: "out" };

// Screen of /t/:type: the terms of a vocabulary, laid out like the content list.
export function TermList() {
  const { type } = useParams();
  const { manifest } = useShell();
  const collection = type ? manifest.collections[type] : undefined;
  if (!type || !collection || collection.kind !== "taxonomy") return <NotFound />;
  return <Terms key={type} type={type} />;
}

// The move of a keyboard step (Alt+↑/↓ among the siblings, Alt+→ into the previous sibling as its last child, Alt+←
// out to right after the parent); null where there is nowhere to go. terms is the whole tree in tree order.
export function keyMove(terms: TreeTerm[], x: TreeTerm, dir: Dir): MoveBody | null {
  const sibs = terms.filter((s) => s.parent === x.parent);
  const i = sibs.findIndex((s) => s.doc === x.doc);
  const prev = sibs[i - 1];
  switch (dir) {
    case "up":
      return i > 0 ? { doc: x.doc, parent: x.parent, pos: i - 1 } : null;
    case "down":
      return i < sibs.length - 1 ? { doc: x.doc, parent: x.parent, pos: i + 1 } : null;
    case "in":
      return prev ? { doc: x.doc, parent: prev.doc, pos: prev.children } : null;
    case "out": {
      const p = terms.find((s) => s.doc === x.parent);
      if (!p) return null;
      const level = terms.filter((s) => s.parent === p.parent);
      return { doc: x.doc, parent: p.parent, pos: level.indexOf(p) + 1 };
    }
  }
}

// The move of a drop of drag before, after or inside (last child of) target; null when nothing would change. A drop
// under its own subtree is sent as it is: the server refuses it.
export function dropMove(terms: TreeTerm[], drag: string, target: string, place: Place): MoveBody | null {
  const d = terms.find((s) => s.doc === drag);
  const at = terms.find((s) => s.doc === target);
  if (!d || !at || drag === target) return null;
  if (place === "inside") return d.parent === at.doc ? null : { doc: drag, parent: at.doc, pos: at.children };
  const level = terms.filter((s) => s.parent === at.parent);
  const rest = level.filter((s) => s.doc !== drag);
  const pos = rest.findIndex((s) => s.doc === target) + (place === "after" ? 1 : 0);
  if (d.parent === at.parent && level.findIndex((s) => s.doc === drag) === pos) return null;
  return { doc: drag, parent: at.parent, pos };
}

// Where in a row the pointer is: the top third drops before it, the bottom third after it, the middle inside it.
function placeOf(e: DragEvent<HTMLElement>): Place {
  const r = e.currentTarget.getBoundingClientRect();
  const y = e.clientY - r.top;
  if (y < r.height / 3) return "before";
  if (y > (r.height * 2) / 3) return "after";
  return "inside";
}

// The rows on screen: the subtree of a folded term is left out.
function visibleOf(terms: TreeTerm[], folded: ReadonlySet<string>): TreeTerm[] {
  const out: TreeTerm[] = [];
  let hideBelow = -1;
  for (const x of terms) {
    if (hideBelow >= 0 && x.depth > hideBelow) continue;
    hideBelow = folded.has(x.doc) && x.children > 0 ? x.depth : -1;
    out.push(x);
  }
  return out;
}

function useSettled(value: string, wait: number): string {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const id = setTimeout(() => setSettled(value), wait);
    return () => clearTimeout(id);
  }, [value, wait]);
  return settled;
}

function Terms({ type }: { type: string }) {
  const { site, manifest, lang } = useShell();
  const phoneFrame = usePhoneFrame();
  const collection = manifest.collections[type]!;
  const vocab = vocabOf(type);
  const locale = lang;
  const navigate = useNavigate();
  const toast = useToast();
  const [text, setText] = useState("");
  const q = useSettled(text.trim(), SEARCH_WAIT);
  const all = useVocabularyTree(site.id, vocab, locale);
  const found = useVocabularyTree(site.id, vocab, locale, q, q !== "");
  const shown = q === "" ? all : found;
  const move = useMoveTerm(site.id, vocab);
  const [folded, setFolded] = useState<ReadonlySet<string>>(() => new Set());
  const [dragging, setDragging] = useState<string | null>(null);
  const [over, setOver] = useState<{ doc: string; place: Place } | null>(null);
  // The term moved by keys: its handle keeps the focus wherever its row goes.
  const focusDoc = useRef<string | null>(null);
  const body = useRef<HTMLTableSectionElement>(null);

  const vocabulary = all.data?.vocabulary;
  const tree = vocabulary?.tree ?? false;
  const searching = q !== "";
  // Moving changes the live site at once: it needs Edit and Publish of the vocabulary. A filtered list
  // lacks the siblings a move is counted among, so it is read-only.
  const canMove = tree && collection.perms.edit && (vocabulary?.publish ?? false) && !searching;
  const terms = shown.data?.terms ?? [];
  const rows = searching ? terms : visibleOf(terms, folded);
  const total = (all.data?.terms ?? []).filter((x) => x.status !== "missing").length;
  const multilingual = terms.some((x) => x.languages.length > 1);
  const label = pluralText(collection);

  useEffect(() => {
    const doc = focusDoc.current;
    if (doc === null) return;
    const handle = Array.from(body.current?.querySelectorAll<HTMLElement>("[data-handle]") ?? []).find((el) => el.dataset.handle === doc);
    // Only a focus the move lost (its row was taken out and put back): never one moved elsewhere since.
    const lost = document.activeElement === null || document.activeElement === document.body;
    if (handle && lost) handle.focus();
  }, [terms]);

  async function send(next: MoveBody) {
    try {
      await move.mutateAsync(next);
    } catch (err) {
      toast.push({ message: moveError(err, itemVars(collection)), tone: "error" });
    }
  }

  function onKey(e: KeyboardEvent<HTMLButtonElement>, x: TreeTerm) {
    const dir = KEYS[e.key];
    if (!e.altKey || !dir) return;
    e.preventDefault();
    if (move.isPending) return;
    const next = keyMove(terms, x, dir);
    focusDoc.current = x.doc;
    if (next) void send(next);
  }

  function drop(target: string, place: Place) {
    if (dragging === null || move.isPending) return;
    const next = dropMove(terms, dragging, target, place);
    focusDoc.current = null;
    if (next) void send(next);
  }

  function toggle(doc: string) {
    setFolded((f) => {
      const next = new Set(f);
      if (!next.delete(doc)) next.add(doc);
      return next;
    });
  }

  // A term not in this language opens in the first language it has.
  const idOf = (x: TreeTerm) => (x.status === "missing" ? (x.languages.find((l) => l.id !== "")?.id ?? "") : x.id);
  const titleOf = (x: TreeTerm) => x.title || t("list.untitled");

  // short: beside the title of a phone, where the whole label has no room.
  const createButton = (short: boolean) =>
    mayCreate(collection, manifest.site) ? (
      <Button variant="primary" icon={<FilePlus size={16} />} aria-label={short ? labelText(collection, "new", "list.new") : undefined} onClick={() => void navigate(`/c/${type}/new`)}>
        {short ? t("editor.phone.new") : labelText(collection, "new", "list.new")}
      </Button>
    ) : undefined;
  const create = createButton(false);

  const isEmpty = all.data?.terms.length === 0;
  const forbidden = all.error instanceof ApiError && all.error.status === 403;
  const span = 3 + (canMove ? 1 : 0) + (multilingual ? 1 : 0);

  return (
    <div className={list.page}>
      {/* The List frame of the content lists: heading and count, search row, flush table, footer. */}
      <header className={list.header}>
        <h1 className={list.heading}>
          <PhoneTitle>{label}</PhoneTitle>
        </h1>
        {phoneFrame.language}
        {all.data && !isEmpty && <span className={list.count}>{t("list.count", { n: total, locale })}</span>}
        <span className={list.grow} />
        {!isEmpty && createButton(phoneFrame.phone)}
      </header>
      {all.isError ? (
        <div className={list.alert}>
          <InlineAlert
            tone="error"
            action={
              forbidden ? undefined : (
                <Button size="sm" onClick={() => void all.refetch()}>
                  {t("common.retry")}
                </Button>
              )
            }
          >
            {forbidden ? t("list.forbidden") : t("shell.loadFailed")}
          </InlineAlert>
        </div>
      ) : isEmpty ? (
        <EmptyState
          icon={<Tags size={24} />}
          title={labelText(collection, "empty", "list.empty.title")}
          description={create ? labelText(collection, "emptyBody", "list.empty.body") : t("list.empty.bodyReadOnly")}
          action={create}
        />
      ) : (
        <>
          <div className={`${list.filterRow} ${filters.bar}`}>
            <label className={filters.search}>
              <Search size={16} aria-hidden="true" />
              <input
                type="search"
                aria-label={t("taxonomy.search", { plural: label.toLowerCase() })}
                placeholder={t("taxonomy.search", { plural: label.toLowerCase() })}
                value={text}
                maxLength={200}
                onChange={(e) => setText(e.target.value)}
              />
            </label>
          </div>
          <div className={`${table.wrap} ${table.flush}`}>
            <table className={table.table} aria-label={label} aria-busy={shown.isPending || undefined}>
              <thead>
                <tr>
                  {canMove && (
                    <th scope="col" className={styles.handleCol}>
                      <span className={table.visuallyHidden}>{t("taxonomy.col.order")}</span>
                    </th>
                  )}
                  <th scope="col">{t("taxonomy.col.name")}</th>
                  <th scope="col" style={{ width: 120 }}>
                    {t("list.col.status")}
                  </th>
                  {multilingual && (
                    <th scope="col" style={{ width: 96 }}>
                      {t("list.col.languages")}
                    </th>
                  )}
                  <th scope="col" className={table.end} style={{ width: 96 }}>
                    {t("taxonomy.col.used")}
                  </th>
                </tr>
              </thead>
              <tbody ref={body}>
                {shown.isPending &&
                  Array.from({ length: SKELETON_ROWS }, (_, n) => (
                    <tr key={`sk-${n}`}>
                      <td colSpan={span}>
                        <Skeleton height={16} />
                      </td>
                    </tr>
                  ))}
                {!shown.isPending && searching && rows.length === 0 && (
                  <tr>
                    <td colSpan={span} className={styles.none}>
                      {t("taxonomy.noMatch", { q })}
                    </td>
                  </tr>
                )}
                {!shown.isPending &&
                  rows.map((x) => {
                    const marker = over?.doc === x.doc && dragging !== x.doc ? styles[over.place] : "";
                    const open = !folded.has(x.doc);
                    return (
                      // Tree rows with fold and drag.
                      <tr
                        key={x.doc}
                        data-level={x.depth + 1}
                        draggable={canMove || undefined}
                        className={`${table.row} ${styles.row} ${dragging === x.doc ? styles.dragging : ""} ${marker ?? ""}`}
                        {...(canMove
                          ? {
                          onDragStart: (e: DragEvent<HTMLTableRowElement>) => {
                            setDragging(x.doc);
                            e.dataTransfer?.setData("text/plain", x.doc); // Firefox starts a drag only with data
                            if (e.dataTransfer) e.dataTransfer.effectAllowed = "move";
                          },
                          onDragOver: (e: DragEvent<HTMLTableRowElement>) => {
                            if (dragging === null) return;
                            e.preventDefault();
                            const place = placeOf(e);
                            if (over?.doc !== x.doc || over.place !== place) setOver({ doc: x.doc, place });
                          },
                          onDragLeave: () => setOver((o) => (o?.doc === x.doc ? null : o)),
                          onDrop: (e: DragEvent<HTMLTableRowElement>) => {
                            e.preventDefault();
                            drop(x.doc, placeOf(e));
                            setOver(null);
                          },
                          onDragEnd: () => {
                            setDragging(null);
                            setOver(null);
                          },
                            }
                          : {})}
                      >
                        {canMove && (
                          <td className={styles.handleCol}>
                            <button
                              type="button"
                              className={styles.handle}
                              data-handle={x.doc}
                              aria-label={t("taxonomy.move", { title: titleOf(x) })}
                              title={t("taxonomy.move.hint")}
                              onKeyDown={(e) => onKey(e, x)}
                            >
                              <GripVertical size={16} aria-hidden="true" />
                            </button>
                          </td>
                        )}
                        <td>
                          <span className={styles.name} style={{ "--depth": x.depth } as CSSProperties}>
                            {tree &&
                              (x.children > 0 && !searching ? (
                                <button
                                  type="button"
                                  className={styles.fold}
                                  aria-expanded={open}
                                  aria-label={t(open ? "taxonomy.fold" : "taxonomy.unfold", { title: titleOf(x) })}
                                  onClick={() => toggle(x.doc)}
                                >
                                  {open ? <ChevronDown size={14} aria-hidden="true" /> : <ChevronRight size={14} aria-hidden="true" />}
                                </button>
                              ) : (
                                <span className={styles.fold} aria-hidden="true" />
                              ))}
                            <Link to={`/c/${type}/${idOf(x)}`} className={list.title} data-title="">
                              {titleOf(x)}
                            </Link>
                          </span>
                        </td>
                        <td>
                          <span className={list.nowrap}>
                            {x.status === "missing" ? <span className={list.by}>{t("lang.missing")}</span> : <StatusPill status={pillOf({ status: x.status, changed: x.languages.find((l) => l.locale === x.locale)?.changed ?? false })} size="sm" />}
                          </span>
                        </td>
                        {multilingual && (
                          <td>
                            {/* One dot per site language. */}
                            <span className={list.langs}>
                              {x.languages.map((l) => {
                                const chip = t("lang.chip", { locale: l.locale, status: shapeWord(shapeOf(l)) });
                                return (
                                  <span key={l.locale} role="img" aria-label={chip} title={chip} className={list.lang}>
                                    {l.locale}
                                    <Dot shape={shapeOf(l)} />
                                  </span>
                                );
                              })}
                            </span>
                          </td>
                        )}
                        <td className={`${table.end} ${styles.count}`}>{x.count}</td>
                      </tr>
                    );
                  })}
              </tbody>
            </table>
          </div>
          {/* Folded terms count too: the footer tells how many the list holds, as for Posts. */}
          {!shown.isPending && terms.length > 0 && (
            <footer className={list.footer}>
              <span className={list.showing}>{t("list.showing", { from: 1, to: terms.length, total: terms.length })}</span>
              <span className={list.grow} />
              {multilingual && <Legend />}
            </footer>
          )}
        </>
      )}
    </div>
  );
}
