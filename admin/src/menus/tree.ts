import type { components } from "../api/schema";

export type MenuOut = components["schemas"]["MenuOut"];
export type ItemOut = components["schemas"]["MenuItemOut"];
export type ItemIn = components["schemas"]["MenuItemIn"];

// Menus are at most three levels deep.
export const MAX_DEPTH = 3;

// One item of the menu being edited. Siblings keep the order they have in the array; key is the stored id, or a
// negative number for an item added here (the API's "new item" id).
export interface Node {
  key: number;
  parent: number;
  kind: "page" | "link";
  type: string;
  doc: string;
  url: string;
  labels: Record<string, string>;
  hidden: boolean;
  // A page added here has no title from the API yet: the picker's.
  title?: string;
}

export type Place = "before" | "inside" | "after";

// The editable nodes of a stored menu: siblings in site order, weight then label in `locale` (the label, else the
// page title, as the website shows it).
export function nodesOf(items: ItemOut[], locale: string): Node[] {
  const label = (i: ItemOut) => i.labels?.[locale] || i.title || "";
  const kids = new Map<number, ItemOut[]>();
  for (const it of items) kids.set(it.parent, [...(kids.get(it.parent) ?? []), it]);
  const out: Node[] = [];
  const walk = (parent: number, depth: number) => {
    if (depth > MAX_DEPTH) return;
    const sorted = [...(kids.get(parent) ?? [])].sort((a, b) => a.weight - b.weight || byCodeUnit(label(a), label(b)));
    for (const it of sorted) {
      out.push({ key: it.id, parent: it.parent, kind: it.kind, type: it.type, doc: it.doc, url: it.url, labels: { ...(it.labels ?? {}) }, hidden: it.hidden });
      walk(it.id, depth + 1);
    }
  };
  walk(0, 1);
  return out;
}

// The site sorts labels with Go's strings.Compare (byte order): "GitHub" before "about". UTF-16 code-unit order
// agrees for the BMP, which menu labels stay in.
const byCodeUnit = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

const childrenOf = (nodes: Node[], parent: number) => nodes.filter((n) => n.parent === parent);

// The nodes top to bottom as the tree shows them, each with its level (1 = top).
export function flatten(nodes: Node[]): { node: Node; depth: number }[] {
  const out: { node: Node; depth: number }[] = [];
  const walk = (parent: number, depth: number) => {
    for (const n of childrenOf(nodes, parent)) {
      out.push({ node: n, depth });
      walk(n.key, depth + 1);
    }
  };
  walk(0, 1);
  return out;
}

function depthOf(nodes: Node[], key: number): number {
  let d = 0;
  for (let k = key; k !== 0 && d <= nodes.length; d++) k = nodes.find((n) => n.key === k)?.parent ?? 0;
  return d;
}

// Levels the subtree of key spans, its own counted.
function heightOf(nodes: Node[], key: number): number {
  return 1 + Math.max(0, ...childrenOf(nodes, key).map((c) => heightOf(nodes, c.key)));
}

function isInside(nodes: Node[], key: number, top: number): boolean {
  for (let k = key, n = 0; k !== 0 && n <= nodes.length; n++) {
    if (k === top) return true;
    k = nodes.find((x) => x.key === k)?.parent ?? 0;
  }
  return false;
}

// Moves key (with its subtree) before, after or inside (as the last child) target. "deep" when the result would
// be more than MAX_DEPTH levels; null when the move makes no sense (onto itself or its own subtree).
export function move(nodes: Node[], key: number, target: number, place: Place): Node[] | "deep" | null {
  const node = nodes.find((n) => n.key === key);
  const at = nodes.find((n) => n.key === target);
  if (!node || !at || isInside(nodes, target, key)) return null;
  const parent = place === "inside" ? target : at.parent;
  if ((parent === 0 ? 0 : depthOf(nodes, parent)) + heightOf(nodes, key) > MAX_DEPTH) return "deep";
  const rest = nodes.filter((n) => n.key !== key);
  const moved = { ...node, parent };
  const i = rest.findIndex((n) => n.key === target);
  if (place === "before") rest.splice(i, 0, moved);
  else if (place === "after") rest.splice(i + 1, 0, moved);
  else rest.push(moved);
  return rest;
}

// The keyboard moves of the row menu; each is null when it is not possible there.
export function moves(nodes: Node[], key: number): Record<"up" | "down" | "in" | "out", Node[] | null> {
  const node = nodes.find((n) => n.key === key);
  const sibs = node ? childrenOf(nodes, node.parent) : [];
  const i = sibs.findIndex((n) => n.key === key);
  const ok = (r: Node[] | "deep" | null) => (Array.isArray(r) ? r : null);
  const prev = sibs[i - 1];
  const next = sibs[i + 1];
  return {
    up: prev ? ok(move(nodes, key, prev.key, "before")) : null,
    down: next ? ok(move(nodes, key, next.key, "after")) : null,
    in: prev ? ok(move(nodes, key, prev.key, "inside")) : null,
    out: node && node.parent !== 0 ? ok(move(nodes, key, node.parent, "after")) : null,
  };
}

// Removes key; its children take its place, in order.
export function remove(nodes: Node[], key: number): Node[] {
  const node = nodes.find((n) => n.key === key);
  if (!node) return nodes;
  const out: Node[] = [];
  for (const n of nodes) {
    if (n.key === key) out.push(...childrenOf(nodes, key).map((c) => ({ ...c, parent: node.parent })));
    else if (n.parent !== key) out.push(n);
  }
  return out;
}

// Weights are the place among siblings, so the website shows the order of the editor whatever the labels.
function weights(nodes: Node[]): Map<number, number> {
  const w = new Map<number, number>();
  const seen = new Map<number, number>();
  for (const n of nodes) {
    const i = seen.get(n.parent) ?? 0;
    w.set(n.key, i);
    seen.set(n.parent, i + 1);
  }
  return w;
}

// The PUT body's items, parents before children.
export function toItems(nodes: Node[]): ItemIn[] {
  const w = weights(nodes);
  return flatten(nodes).map(({ node: n }) => ({
    id: n.key,
    parent: n.parent,
    weight: w.get(n.key) ?? 0,
    kind: n.kind,
    type: n.kind === "page" ? n.type : undefined,
    doc: n.kind === "page" ? n.doc : undefined,
    url: n.kind === "link" ? n.url : undefined,
    labels: n.labels,
    hidden: n.hidden,
  }));
}

// How many items differ from the stored menu: added, removed, moved or edited.
export function countChanges(base: Node[], nodes: Node[]): number {
  const before = new Map(toItems(base).map((i) => [i.id, JSON.stringify(i)]));
  const after = toItems(nodes);
  let n = 0;
  for (const i of after) if (before.get(i.id) !== JSON.stringify(i)) n++;
  const kept = new Set(after.map((i) => i.id));
  for (const id of before.keys()) if (!kept.has(id)) n++;
  return n;
}
