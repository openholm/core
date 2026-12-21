import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { callJSON } from "../api/client";
import { ApiError } from "../api/errors";
import type { components } from "../api/schema";
import { t } from "../i18n/t";

// Hand-typed client of the taxonomy module's API (module operations are not in the core's generated types). Keep it
// in step with openholm.com/modules/taxonomy/api.go (vocabularyOut, treeTermOut, termOut, moveOut).

type LangOut = components["schemas"]["LangOut"];

export interface Vocabulary {
  name: string;
  // Terms nest (categories); false: a flat list (tags).
  tree: boolean;
  label: string;
  // The caller may create terms.
  create: boolean;
  // The caller may publish terms; moving a term needs it too.
  publish: boolean;
}

// One term of the tree, in the view's language.
export interface TreeTerm {
  // The term's id: what a terms field stores and what /move takes.
  doc: string;
  // The term's row in the view's language; empty when it has none.
  id: string;
  title: string;
  slug: string;
  locale: string;
  status: "draft" | "published" | "missing";
  languages: LangOut[];
  // The parent term's doc; empty at the top level.
  parent: string;
  // 0 at the top level.
  depth: number;
  // Its place among its siblings, 0 first.
  pos: number;
  // Entries linked to it or to a term below it.
  count: number;
  // Terms right under it.
  children: number;
  // Titles of its ancestors, joined by " › ".
  path: string;
}

export interface VocabularyTree {
  vocabulary: Vocabulary;
  // In tree order: each term, then its subtree.
  terms: TreeTerm[];
}

export interface CreatedTerm {
  doc: string;
  id: string;
  title: string;
  slug: string;
  locale: string;
  status: "draft" | "published";
  parent: string;
  path: string;
}

export interface MoveBody {
  doc: string;
  // The new parent's doc; empty: the top level.
  parent: string;
  // Its place among the new siblings (the term itself left out), 0 first; absent: after the placed ones, by title.
  pos?: number;
}

const TAXONOMY_PREFIX = "taxonomy.";

// The vocabulary's name in the module's paths: the content type without "taxonomy." (taxonomy.blog_categories →
// blog_categories).
export const vocabOf = (type: string) => (type.startsWith(TAXONOMY_PREFIX) ? type.slice(TAXONOMY_PREFIX.length) : type);

const base = (site: number, vocab: string) => `/modules/taxonomy/${site}/vocabularies/${encodeURIComponent(vocab)}`;

const treesKey = (site: number, vocab: string) => ["taxonomy-tree", site, vocab] as const;
export const treeKey = (site: number, vocab: string, locale: string, q: string) => [...treesKey(site, vocab), locale, q] as const;

// The vocabulary and its terms in tree order; q keeps the terms whose title contains it, with their ancestors.
export function vocabularyTreeQuery(site: number, vocab: string, locale: string, q = "") {
  return {
    queryKey: treeKey(site, vocab, locale, q),
    queryFn: () => {
      const query = new URLSearchParams();
      if (locale) query.set("locale", locale);
      if (q) query.set("q", q);
      const qs = query.toString();
      return callJSON<VocabularyTree>("GET", `${base(site, vocab)}/tree${qs ? `?${qs}` : ""}`);
    },
  };
}

export function useVocabularyTree(site: number, vocab: string, locale: string, q = "", enabled = true) {
  return useQuery({ ...vocabularyTreeQuery(site, vocab, locale, q), enabled });
}

// Creates a term (live when the caller may publish the vocabulary, else a draft); the trees are read again.
export function useCreateTerm(site: number, vocab: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (body: { title: string; locale?: string; parent?: string }) => callJSON<CreatedTerm>("POST", `${base(site, vocab)}/terms`, body),
    onSettled: () => client.invalidateQueries({ queryKey: treesKey(site, vocab) }),
  });
}

// Puts a term under a parent at a place, live at once. The unfiltered trees show the move before the answer; a
// refused move puts them back. Either way they are read again.
export function useMoveTerm(site: number, vocab: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (body: MoveBody) => callJSON<{ doc: string; parent: string; pos: number }>("POST", `${base(site, vocab)}/move`, body),
    onMutate: async (body) => {
      await client.cancelQueries({ queryKey: treesKey(site, vocab) });
      const before = client.getQueriesData<VocabularyTree>({ queryKey: treesKey(site, vocab) });
      for (const [key, data] of before) {
        // A filtered tree lacks terms the move may need; it waits for the fresh one.
        if (data && key[4] === "") client.setQueryData<VocabularyTree>(key, { ...data, terms: applyMove(data.terms, body) });
      }
      return { before };
    },
    onError: (_err, _body, context) => {
      for (const [key, data] of context?.before ?? []) client.setQueryData(key, data);
    },
    onSettled: () => client.invalidateQueries({ queryKey: treesKey(site, vocab) }),
  });
}

// The toast of a refused move; vars name one term ({item}: "category").
export function moveError(err: unknown, vars: Record<string, string>): string {
  if (err instanceof ApiError && err.code === "taxonomy.cycle") return t("taxonomy.move.cycle", vars);
  if (err instanceof ApiError && err.status === 403) return t("taxonomy.move.forbidden", vars);
  return t("taxonomy.move.failed", vars);
}

// The terms of a tree with doc moved under body.parent at body.pos (without a pos: last), depth, pos and children
// worked out again. A move under itself or below changes nothing (the server refuses it).
export function applyMove(terms: TreeTerm[], body: MoveBody): TreeTerm[] {
  const { doc, parent } = body;
  const byDoc = new Map(terms.map((x) => [x.doc, x]));
  if (!byDoc.has(doc) || (parent !== "" && !byDoc.has(parent))) return terms;
  for (let p = parent, n = 0; p !== "" && n <= terms.length; p = byDoc.get(p)?.parent ?? "", n++) if (p === doc) return terms;

  const kids = new Map<string, string[]>();
  for (const x of terms) {
    if (x.doc === doc) continue;
    kids.set(x.parent, [...(kids.get(x.parent) ?? []), x.doc]);
  }
  const level = kids.get(parent) ?? [];
  const at = body.pos === undefined || body.pos < 0 ? level.length : Math.min(body.pos, level.length);
  level.splice(at, 0, doc);
  kids.set(parent, level);

  const out: TreeTerm[] = [];
  const walk = (under: string, depth: number) => {
    (kids.get(under) ?? []).forEach((d, pos) => {
      const x = byDoc.get(d)!;
      out.push({ ...x, parent: under, depth, pos, children: kids.get(d)?.length ?? 0 });
      walk(d, depth + 1);
    });
  };
  walk("", 0);
  return out;
}
