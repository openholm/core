import { Check, ChevronDown, ChevronRight, ChevronUp, Plus, X } from "lucide-react";
import type { ReactNode } from "react";
import { useId, useMemo, useRef, useState } from "react";
import { TagsField } from "../forms/TagsField";
import { t, tOr } from "../i18n/t";
import { useMediaScope } from "../media/scope";
import { useAlive } from "../media/useUpload";
import { Checkbox, Field } from "../ui";
import type { TreeTerm } from "./api";
import { useCreateTerm, useVocabularyTree } from "./api";
import styles from "./TermsField.module.css";

export interface TermsFieldProps {
  label: string;
  hint?: string;
  error?: string;
  required: boolean;
  value: unknown;
  // undefined removes the value; an emptied list is reported as [] (the form drops an optional one).
  onChange: (value: unknown) => void;
  pointer: string;
  // From "x-openholm-terms": the vocabulary's name ("blog_tags"), the most terms (1: a single choice, 0: no limit) and
  // whether the picker may create terms.
  vocabulary: string;
  max: number;
  create: boolean;
  // The disabled fieldset covers the controls; the panel must not open either.
  readOnly?: boolean;
}

// "x-openholm-widget": "terms": the value is a list of term doc ids, in order, the first the main term. A flat
// vocabulary is a tag input; a tree vocabulary shows the tree with checkboxes when opened and turns into a combobox
// list of matches with their paths while typing. Max 1 is a single choice: no chips, the chosen term stands in the
// control (as in a combobox) with a clear button, rows are radios.
export function TermsField(p: TermsFieldProps) {
  const scope = useMediaScope();
  // A form shown alone, outside the shell: no site to ask, so the ids are edited as the strings they are.
  if (scope === null || p.vocabulary === "") {
    const { label, hint, error, required, value, onChange, pointer, max } = p;
    return (
      <TagsField
        label={label}
        hint={hint}
        error={error}
        required={required}
        value={value}
        onChange={onChange}
        pointer={pointer}
        maxItems={max > 0 ? max : undefined}
      />
    );
  }
  return <TermsPicker {...p} site={scope.site} locale={scope.locale} />;
}

// What a chip and a row need of a term; a term created here has it before the tree is read again.
type Shown = Pick<TreeTerm, "doc" | "title" | "path" | "status" | "parent" | "count" | "children" | "depth">;

type Row = { kind: "term"; term: Shown } | { kind: "create" } | { kind: "clear" };

const fold = (s: string) => s.toLocaleLowerCase();

// The title with the matched part marked.
function marked(title: string, query: string): ReactNode {
  const at = query === "" ? -1 : fold(title).indexOf(fold(query));
  if (at < 0) return title;
  return (
    <>
      {title.slice(0, at)}
      <mark className={styles.mark}>{title.slice(at, at + query.length)}</mark>
      {title.slice(at + query.length)}
    </>
  );
}

const fullPath = (x: Shown) => (x.path ? `${x.path} › ${x.title}` : x.title);

const idsOf = (value: unknown) => (Array.isArray(value) ? [...new Set(value.filter((v): v is string => typeof v === "string"))] : []);

function TermsPicker(props: TermsFieldProps & { site: number; locale: string }) {
  const { label, hint, error, required, value, onChange, pointer, vocabulary, max, create, readOnly, site, locale } = props;
  const uid = useId();
  const listId = `${uid}-list`;
  const tree = useVocabularyTree(site, vocabulary, locale);
  const createTerm = useCreateTerm(site, vocabulary);
  const wrap = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  // The term row last highlighted in the list: a new term goes under its parent.
  const [lastTerm, setLastTerm] = useState<string | null>(null);
  // Folded branches of the tree panel; set each time the panel opens.
  const [folded, setFolded] = useState<Set<string>>(new Set());
  const [problem, setProblem] = useState<string>();
  // Terms created here, until the tree read again has them.
  const [created, setCreated] = useState<Map<string, Shown>>(new Map());
  // A create answers after the render that sent it: it writes over the latest value with the latest onChange (a
  // sibling field may have changed meanwhile), and only while the field is still here.
  const alive = useAlive();
  const valueRef = useRef(value);
  valueRef.current = value;
  const changeRef = useRef(onChange);
  changeRef.current = onChange;

  const data = tree.data;
  const terms = useMemo(() => data?.terms ?? [], [data]);
  const byDoc = useMemo(() => new Map<string, Shown>(terms.map((x) => [x.doc, x])), [terms]);
  const find = (doc: string) => byDoc.get(doc) ?? created.get(doc);
  const isTree = data?.vocabulary.tree ?? false;
  const single = max === 1;
  const canCreate = create && (data?.vocabulary.create ?? false);
  const plural = data ? tOr(data.vocabulary.label, data.vocabulary.label).toLowerCase() : "";

  // The ids the field shows: terms of the tree, or created here. The others (a trashed or purged term; all of them
  // while the tree loads or failed) show nothing and stay in the value, in their place, on every write: a restored
  // term comes back linked.
  const ids = data ? idsOf(value).filter((id) => find(id) !== undefined) : [];
  const chosen = new Set(ids);
  const ancestors = new Set<string>();
  for (const id of ids) {
    for (let p = find(id)?.parent ?? "", n = 0; p !== "" && n <= terms.length; p = byDoc.get(p)?.parent ?? "", n++) ancestors.add(p);
  }

  // The list while typing: terms whose title has the text, in tree order; then Create or, without it, Clear.
  const title = query.trim();
  const matches: Shown[] = title === "" ? [] : terms.filter((x) => fold(x.title).includes(fold(title)));
  const branchTerm = matches.find((x) => x.doc === lastTerm) ?? matches[0];
  const branch = isTree && branchTerm ? branchTerm.parent : "";
  const taken = terms.some((x) => x.parent === branch && fold(x.title) === fold(title));
  const rows: Row[] = matches.map((term) => ({ kind: "term", term }));
  if (title !== "" && canCreate && !taken) rows.push({ kind: "create" });
  else if (title !== "" && !canCreate && matches.length === 0) rows.push({ kind: "clear" });

  // The tree panel: an empty query in a tree vocabulary; folded branches hide what is below them.
  const visible: Shown[] = [];
  let hideBelow = -1;
  for (const x of terms) {
    if (hideBelow >= 0 && x.depth > hideBelow) continue;
    hideBelow = folded.has(x.doc) ? x.depth : -1;
    visible.push(x);
  }

  const listMode = open && title !== "" && data !== undefined;
  const panelMode = open && title === "" && isTree;
  const count = listMode ? rows.length : panelMode ? visible.length : 0;
  const at = Math.min(active, count - 1);
  const rowId = (i: number) => `${uid}-row-${i}`;
  // The tree's position data: a term's place among all the children of its parent (a fold hides a branch's children,
  // never its siblings).
  const siblings = new Map<string, string[]>();
  if (panelMode) for (const x of terms) siblings.set(x.parent, [...(siblings.get(x.parent) ?? []), x.doc]);

  const write = (next: string[]) => {
    setProblem(undefined);
    changeRef.current(next);
  };

  // Adds a term after the stored ones; max 1 replaces the choice (a hidden id too: one id cannot stand beside
  // another). Returns false (and says why) when it cannot. The limit counts the hidden ids, as the schema does.
  const add = (term: Shown): boolean => {
    const all = idsOf(valueRef.current);
    if (all.includes(term.doc)) {
      if (single) return true;
      setProblem(t("forms.tags.duplicate", { tag: term.title }));
      return false;
    }
    if (single) {
      write([term.doc]);
      return true;
    }
    if (max > 0 && all.length >= max) {
      setProblem(t("forms.error.maxItems", { max }));
      return false;
    }
    write([...all, term.doc]);
    return true;
  };
  const remove = (doc: string) => write(idsOf(valueRef.current).filter((x) => x !== doc));
  const toggle = (term: Shown) => (chosen.has(term.doc) && !single ? remove(term.doc) : add(term));

  function show() {
    if (open || readOnly) return;
    // The branches of the chosen terms open, the others fold.
    setFolded(new Set(terms.filter((x) => x.children > 0 && !chosen.has(x.doc) && !ancestors.has(x.doc)).map((x) => x.doc)));
    setActive(0);
    setOpen(true);
  }
  function close() {
    setOpen(false);
    setQuery("");
    setLastTerm(null);
  }
  function edit(text: string) {
    setProblem(undefined);
    setQuery(text);
    setActive(0);
    setLastTerm(null);
    if (!open) show();
  }
  function highlight(i: number) {
    setActive(i);
    const row = listMode ? rows[i] : undefined;
    if (row?.kind === "term") setLastTerm(row.term.doc);
  }
  function jump(to: number) {
    highlight(to);
    document.getElementById(rowId(to))?.scrollIntoView?.({ block: "nearest" });
  }
  function move(by: number) {
    if (!open) return show();
    if (count === 0) return;
    jump((at + by + count) % count);
  }
  function setFold(doc: string, on: boolean) {
    setFolded((f) => {
      const next = new Set(f);
      if (on) next.add(doc);
      else next.delete(doc);
      return next;
    });
  }

  async function make() {
    if (createTerm.isPending) return;
    // A full list says so before a term is made that could not be added.
    if (!single && max > 0 && idsOf(valueRef.current).length >= max) {
      setProblem(t("forms.error.maxItems", { max }));
      return;
    }
    const body = { title, locale, ...(branch ? { parent: branch } : {}) };
    close();
    try {
      const res = await createTerm.mutateAsync(body);
      if (!alive.current) return;
      const term: Shown = { doc: res.doc, title: res.title, path: res.path, status: res.status, parent: res.parent, count: 0, children: 0, depth: 0 };
      setCreated((m) => new Map(m).set(res.doc, term));
      add(term);
    } catch {
      if (alive.current) setProblem(t("taxonomy.field.createFailed", { title }));
    }
  }

  function pick(row: Row | undefined) {
    if (!row) return;
    if (row.kind === "clear") {
      setQuery("");
      setActive(0);
      return;
    }
    if (row.kind === "create") {
      void make();
      return;
    }
    if (add(row.term)) close();
  }

  const shown = problem ?? error ?? (tree.isError ? t("taxonomy.field.loadFailed") : undefined);
  const chips = ids.map((id) => find(id)).filter((x): x is Shown => x !== undefined);
  // Max 1: the chosen term stands in the control while nothing is typed.
  const current = single && query === "" ? chips[0] : undefined;
  const termText = (x: Shown) => (
    <>
      {isTree && x.path && <span className={styles.path}>{`${x.path} › `}</span>}
      {x.title || t("list.untitled")}
      {x.status === "draft" && <span className={styles.draft}>{t("ui.status.draft")}</span>}
    </>
  );

  return (
    <Field label={label} hint={hint} error={shown} required={required}>
      {(c) => (
        <div
          ref={wrap}
          className={styles.wrap}
          onBlur={(e) => {
            // Moving within the field (a checkbox of the panel) keeps it open.
            if (!wrap.current?.contains(e.relatedTarget as Node | null)) close();
          }}
        >
          <div
            className={[styles.box, chips.length === 0 ? styles.empty : "", shown ? styles.invalid : ""].filter(Boolean).join(" ")}
            onClick={(e) => {
              if ((e.target as HTMLElement).closest("button")) return;
              input.current?.focus();
              show();
            }}
          >
            {current && <span className={styles.value}>{termText(current)}</span>}
            {!single &&
              chips.map((x) => {
                const name = x.title || t("list.untitled");
                return (
                  <span key={x.doc} className={styles.tag}>
                    {termText(x)}
                    {/* Disabled: the chips without their remove button. */}
                    {!readOnly && (
                      <button
                        type="button"
                        className={styles.remove}
                        aria-label={t("forms.tags.remove", { tag: name })}
                        onClick={() => {
                          remove(x.doc);
                          input.current?.focus();
                        }}
                      >
                        <X size={14} aria-hidden="true" />
                      </button>
                    )}
                  </span>
                );
              })}
            <input
              {...c}
              ref={input}
              type="text"
              role="combobox"
              aria-expanded={listMode || panelMode}
              aria-controls={listId}
              aria-autocomplete="list"
              aria-activedescendant={(listMode || panelMode) && at >= 0 ? rowId(at) : undefined}
              autoComplete="off"
              spellCheck={false}
              className={styles.input}
              data-pointer={pointer}
              placeholder={chips.length > 0 && (!single || current) ? undefined : isTree && plural ? t("taxonomy.search", { plural }) : t("forms.tags.placeholder")}
              value={query}
              onChange={(e) => edit(e.target.value)}
              onClick={show}
              onKeyDown={(e) => {
                switch (e.key) {
                  case "ArrowDown":
                    e.preventDefault();
                    move(1);
                    break;
                  case "ArrowUp":
                    e.preventDefault();
                    move(-1);
                    break;
                  case "ArrowRight":
                  case "ArrowLeft": {
                    // In the tree panel the arrows fold and unfold the highlighted branch.
                    const x = panelMode ? visible[at] : undefined;
                    if (!x || x.children === 0) return;
                    e.preventDefault();
                    setFold(x.doc, e.key === "ArrowLeft");
                    break;
                  }
                  case "Home":
                  case "End":
                    // In the tree panel they move to the first and last visible row; typing keeps the caret keys.
                    if (!panelMode || count === 0) return;
                    e.preventDefault();
                    jump(e.key === "Home" ? 0 : count - 1);
                    break;
                  case " ":
                    // Nothing is typed in the tree panel: Space checks the highlighted row, as on a tree.
                    if (!panelMode || !visible[at]) return;
                    e.preventDefault();
                    toggle(visible[at]);
                    break;
                  case "Enter":
                    // Enter picks; it never submits the surrounding form.
                    e.preventDefault();
                    if (listMode) pick(rows[at]);
                    else if (panelMode && visible[at]) toggle(visible[at]);
                    break;
                  case "Escape":
                    // Closes and keeps the old value.
                    if (!open && query === "") return;
                    e.preventDefault();
                    close();
                    break;
                  case "Backspace":
                    if (query === "" && ids.length > 0) {
                      e.preventDefault();
                      remove(ids[ids.length - 1]!);
                    }
                    break;
                }
              }}
            />
            {single && chips[0] && !readOnly && (
              <button
                type="button"
                className={styles.remove}
                aria-label={t("taxonomy.field.clearValue", { label })}
                onClick={() => {
                  remove(chips[0]!.doc);
                  input.current?.focus();
                }}
              >
                <X size={14} aria-hidden="true" />
              </button>
            )}
            {isTree &&
              (panelMode ? (
                <ChevronUp className={styles.chevron} size={16} aria-hidden="true" />
              ) : (
                <ChevronDown className={styles.chevron} size={16} aria-hidden="true" />
              ))}
          </div>

          {listMode && (
            // Keeps the focus in the input, so blur does not close the list before the pick.
            <div
              id={listId}
              role="listbox"
              aria-label={label}
              aria-multiselectable={single ? undefined : true}
              className={styles.menu}
              onMouseDown={(e) => e.preventDefault()}>
              {matches.length === 0 && (
                <p className={styles.nothing}>
                  {t("taxonomy.field.none", { plural, query: title })}
                  {!canCreate && ` ${t("taxonomy.field.noCreate", { plural })}`}
                </p>
              )}
              {rows.map((row, i) => {
                const props = {
                  id: rowId(i),
                  role: "option",
                  className: `${styles.option} ${i === at ? styles.active : ""}`,
                  onMouseEnter: () => highlight(i),
                  onClick: () => pick(row),
                };
                if (row.kind === "term") {
                  const x = row.term;
                  return (
                    <div key={x.doc} {...props} aria-selected={chosen.has(x.doc)}>
                      {single && <span className={`${styles.radio} ${chosen.has(x.doc) ? styles.on : ""}`} aria-hidden="true" />}
                      <span className={styles.title}>
                        {marked(x.title, title)}
                        {isTree && x.path && <span className={styles.where}>{` — ${x.path}`}</span>}
                      </span>
                      {!single && chosen.has(x.doc) && <Check className={styles.check} size={16} aria-hidden="true" />}
                      <span className={styles.count}>{x.count}</span>
                    </div>
                  );
                }
                const parent = row.kind === "create" && branch ? find(branch) : undefined;
                return (
                  <div key={row.kind} {...props} aria-selected={false} className={`${props.className} ${matches.length > 0 ? styles.sep : ""}`}>
                    {row.kind === "create" ? (
                      <>
                        <Plus size={16} aria-hidden="true" />
                        <span className={styles.title}>
                          {t("taxonomy.field.create", { title })}
                          {parent && <span className={styles.where}>{` ${t("taxonomy.field.createIn", { path: fullPath(parent) })}`}</span>}
                        </span>
                      </>
                    ) : (
                      <>
                        <X size={16} aria-hidden="true" />
                        {t("taxonomy.field.clear")}
                      </>
                    )}
                  </div>
                );
              })}
            </div>
          )}

          {panelMode && (
            // The tree panel, a WAI-ARIA tree: the focus stays in the input, which points at the highlighted row; the
            // checkboxes and fold buttons are no tab stops (Tab leaves the field); a click still reaches the checkbox.
            // Max 1: radios.
            <div id={listId} role="tree" aria-label={label} aria-multiselectable={single ? undefined : true} className={styles.menu} onMouseDown={(e) => e.preventDefault()}>
              {visible.length === 0 && <p className={styles.nothing}>{tree.isPending ? "…" : t("taxonomy.field.empty", { plural })}</p>}
              {visible.map((x, i) => {
                const isOpen = x.children > 0 && !folded.has(x.doc);
                const name = x.title || t("list.untitled");
                const kin = siblings.get(x.parent) ?? [];
                return (
                  <div
                    key={x.doc}
                    id={rowId(i)}
                    role="treeitem"
                    aria-label={name}
                    aria-level={x.depth + 1}
                    aria-setsize={kin.length}
                    aria-posinset={kin.indexOf(x.doc) + 1}
                    aria-expanded={x.children > 0 ? isOpen : undefined}
                    aria-checked={chosen.has(x.doc) ? true : ancestors.has(x.doc) ? "mixed" : false}
                    className={`${styles.row} ${i === at ? styles.active : ""}`}
                    style={{ paddingLeft: `calc(${x.depth} * var(--openholm-space-20) + var(--openholm-space-4))` }}
                    onMouseEnter={() => setActive(i)}
                  >
                    {x.children > 0 ? (
                      <button
                        type="button"
                        tabIndex={-1}
                        className={styles.twig}
                        aria-expanded={isOpen}
                        aria-label={t(isOpen ? "taxonomy.fold" : "taxonomy.unfold", { title: name })}
                        onClick={() => setFold(x.doc, isOpen)}
                      >
                        {isOpen ? <ChevronDown size={14} aria-hidden="true" /> : <ChevronRight size={14} aria-hidden="true" />}
                      </button>
                    ) : (
                      <span className={styles.twig} aria-hidden="true" />
                    )}
                    {single ? (
                      <label className={styles.choice}>
                        <input
                          type="radio"
                          tabIndex={-1}
                          name={`${uid}-pick`}
                          className={styles.native}
                          checked={chosen.has(x.doc)}
                          onChange={() => {
                            // A single choice is made: the panel closes.
                            if (add(x)) close();
                          }}
                        />
                        <span className={styles.radio} aria-hidden="true" />
                        <span>{name}</span>
                      </label>
                    ) : (
                      <Checkbox label={name} tabIndex={-1} checked={chosen.has(x.doc)} indeterminate={!chosen.has(x.doc) && ancestors.has(x.doc)} onChange={() => toggle(x)} />
                    )}
                    <span className={styles.count}>{x.count}</span>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      )}
    </Field>
  );
}
