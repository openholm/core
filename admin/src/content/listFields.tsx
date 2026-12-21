import { useQueries } from "@tanstack/react-query";
import { humanize } from "../forms/fields";
import { t, tOr } from "../i18n/t";
import { Popover } from "../media/Popover";
import type { Manifest } from "../shell/context";
import { vocabularyTreeQuery } from "../taxonomy/api";
import { Avatar, Checkbox } from "../ui";
import type { TableColumn } from "../ui";
import { isObject } from "./draft";
import styles from "./EntryList.module.css";
import type { Entry } from "./useEntry";
import { entriesQuery } from "./useEntry";

type Collection = Manifest["collections"][string];

// A field of the collection's listFields the list can show: the terms of a vocabulary ("x-openholm-widget": "terms")
// or documents ("x-openholm-widget": "ref").
type ListField = { name: string; label: string } & ({ kind: "terms"; vocabulary: string } | { kind: "ref"; types: string[]; single: boolean });

export function listFieldsOf(collection: Pick<Collection, "fields" | "listFields">): ListField[] {
  const props = isObject(collection.fields) ? collection.fields["properties"] : undefined;
  if (!isObject(props)) return [];
  const out: ListField[] = [];
  for (const name of collection.listFields ?? []) {
    const prop = props[name];
    if (!isObject(prop)) continue;
    const label = tOr(prop["x-openholm-label"], typeof prop["title"] === "string" ? prop["title"] : humanize(name));
    const terms = prop["x-openholm-terms"];
    const ref = prop["x-openholm-ref"];
    if (prop["x-openholm-widget"] === "terms" && isObject(terms) && typeof terms["vocabulary"] === "string") {
      out.push({ name, label, kind: "terms", vocabulary: terms["vocabulary"] });
    } else if (prop["x-openholm-widget"] === "ref" && isObject(ref) && Array.isArray(ref["types"])) {
      const types = ref["types"].filter((x): x is string => typeof x === "string");
      out.push({ name, label, kind: "ref", types, single: prop["type"] === "string" });
    }
  }
  return out;
}

// The ids a row's field holds: a list of term or document ids, or one document id.
function idsIn(e: Entry, name: string): string[] {
  const v = isObject(e.fields) ? e.fields[name] : undefined;
  if (typeof v === "string") return v === "" ? [] : [v];
  return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
}

// Whether a row's listFields field holds one of ids (the list's and the saved views' filter).
export const fieldMatchOf = (e: Entry, name: string, ids: string[]) => idsIn(e, name).some((id) => ids.includes(id));

// What the list shows of its listFields: the terms after the title as muted text ("nats · homelab"), a column per
// reference (Author: initials and name), and a filter chip per field (dashed while unset, filled when applied; a
// checked list; rows filter as the checks change). What is picked lives in the list's params (picked, field → ids);
// the list filters its rows with fieldMatch.
export function useListFields(
  site: number,
  collection: Collection,
  locale: string,
  rows: Entry[],
  picked: Record<string, string[]> = {},
  setPicked: (next: Record<string, string[]>) => void = () => {},
) {
  const fields = listFieldsOf(collection);
  const vocabularies = [...new Set(fields.flatMap((f) => (f.kind === "terms" ? [f.vocabulary] : [])))];
  const types = [...new Set(fields.flatMap((f) => (f.kind === "ref" ? f.types : [])))];
  const trees = useQueries({ queries: vocabularies.map((v) => vocabularyTreeQuery(site, v, locale)) });
  const lists = useQueries({ queries: types.map((type) => entriesQuery(site, type)) });

  // Titles by id: of the terms of each vocabulary ("Tutorials › Go" for a nested one), and of the documents.
  const termNames = new Map<string, Map<string, string>>();
  vocabularies.forEach((v, i) => {
    termNames.set(v, new Map((trees[i]?.data?.terms ?? []).map((x) => [x.doc, x.path ? `${x.path} › ${x.title}` : x.title])));
  });
  const docNames = new Map<string, string>();
  types.forEach((_, i) => {
    for (const e of lists[i]?.data ?? []) if (e.docId) docNames.set(e.docId, e.title || t("list.untitled"));
  });
  const nameOf = (f: ListField, id: string) => (f.kind === "terms" ? termNames.get(f.vocabulary)?.get(id) : docNames.get(id));
  const namesIn = (e: Entry, f: ListField) => idsIn(e, f.name).flatMap((id) => nameOf(f, id) ?? []);

  const fieldMatch = fieldMatchOf;

  // The terms after the title: one muted text per terms field, its titles joined by " · ", the full text on hover.
  const afterTitle = (e: Entry) => {
    const texts = fields.flatMap((f) => (f.kind === "terms" ? [{ name: f.name, text: namesIn(e, f).join(" · ") }] : [])).filter((x) => x.text !== "");
    if (texts.length === 0) return null;
    return (
      <span className={styles.terms}>
        {/* Keyed by the field: two fields can have the same text. */}
        {texts.map(({ name, text }) => (
          <span key={name} className={styles.termText} title={text}>
            {text}
          </span>
        ))}
      </span>
    );
  };

  const columns: TableColumn<Entry>[] = fields.flatMap((f) =>
    f.kind === "ref"
      ? [
          {
            key: `field:${f.name}`,
            header: f.label,
            render: (e: Entry) => {
              const names = namesIn(e, f);
              if (names.length === 0) return null;
              return f.single ? (
                <span className={styles.person}>
                  {/* The name beside it says who; the initials are decoration. */}
                  <span aria-hidden="true" className={styles.avatar}>
                    <Avatar name={names[0]!} size="xs" />
                  </span>
                  {names[0]}
                </span>
              ) : (
                <span className={styles.person}>{names.join(", ")}</span>
              );
            },
          },
        ]
      : [],
  );

  // Ref chips first, then terms (the design's order: Author, Tags).
  const order = [...fields.filter((f) => f.kind === "ref"), ...fields.filter((f) => f.kind === "terms")];
  const chips = order.map((f) => {
    const on = picked[f.name] ?? [];
    // The values the rows use, with how many rows use each; a checked one stays though no row has it.
    const counts = new Map<string, number>();
    for (const e of rows) for (const id of new Set(idsIn(e, f.name))) counts.set(id, (counts.get(id) ?? 0) + 1);
    const options = [...new Set([...counts.keys(), ...on])]
      .map((id) => ({ id, name: nameOf(f, id) ?? "", n: counts.get(id) ?? 0 }))
      .filter((o) => o.name !== "")
      .sort((a, b) => a.name.localeCompare(b.name));
    const names = on.flatMap((id) => nameOf(f, id) ?? []);
    return {
      name: f.name,
      label: f.label,
      applied: on.length > 0,
      text: names.length > 0 ? `${f.label}: ${names.join(", ")}` : f.label,
      clear: () => setPicked({ ...picked, [f.name]: [] }),
      node: (
        <Popover
          key={f.name}
          label={f.label}
          triggerClass={`${styles.chip} ${on.length > 0 ? styles.chipOn : ""}`}
          trigger={names.length > 0 ? `${f.label}: ${names.join(", ")}` : f.label}
        >
          {() => (
            <div className={styles.options}>
              {options.map((o) => (
                <div key={o.id} className={styles.option}>
                  <Checkbox
                    label={o.name}
                    checked={on.includes(o.id)}
                    onChange={(checked) => setPicked({ ...picked, [f.name]: checked ? [...on, o.id] : on.filter((x) => x !== o.id) })}
                  />
                  <span className={styles.optionCount}>{o.n}</span>
                </div>
              ))}
            </div>
          )}
        </Popover>
      ),
    };
  });

  // The first name a row's field shows (the Author column's sort).
  const firstName = (e: Entry, name: string) => {
    const f = fields.find((x) => x.name === name);
    return f ? (namesIn(e, f)[0] ?? "") : "";
  };

  return { afterTitle, columns, chips, fieldMatch, firstName, names: fields.map((f) => f.name) };
}
