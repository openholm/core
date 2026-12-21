import { useQueries } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { api } from "../../api/client";
import { unwrap } from "../../api/errors";
import { pluralText } from "../../content/labels";
import { t } from "../../i18n/t";
import type { Manifest } from "../context";
import type { Command } from "./commands";
import type { RecentItem } from "./recent";

// One line of the palette: it either opens a route (and may open in a new tab) or runs a command.
export interface Result {
  id: string;
  label: string;
  sub?: string;
  keys?: string;
  route?: string;
  recent?: RecentItem;
  run?: () => void;
}

export interface Group {
  title: string;
  results: Result[];
}

const WAIT = 200;
const PER_TYPE = 5;

function useSettled(value: string): string {
  const [settled, setSettled] = useState(value);
  useEffect(() => {
    const id = setTimeout(() => setSettled(value), WAIT);
    return () => clearTimeout(id);
  }, [value]);
  return value === "" ? "" : settled;
}

const has = (text: string, q: string) => text.toLowerCase().includes(q.toLowerCase());

// What the palette lists for the typed text: recent items when empty; commands only after ">"; otherwise matching
// screens, commands and documents (title or slug contains the text, in the working language, each content type).
export function usePaletteResults(text: string, site: number, manifest: Manifest, lang: string, commands: Command[], recent: RecentItem[]): Group[] {
  const commandMode = text.startsWith(">");
  const q = (commandMode ? text.slice(1) : text).trim();
  const settled = useSettled(commandMode ? "" : q);
  const types = Object.keys(manifest.collections);
  const docs = useQueries({
    queries: types.map((type) => ({
      queryKey: ["palette", site, type, lang, settled],
      enabled: settled !== "",
      staleTime: 30_000,
      queryFn: async () =>
        unwrap(await api.GET("/sites/{site}/collections/{type}/entries", { params: { path: { site, type }, query: { locale: lang, q: settled } } })) ?? [],
    })),
  });

  const cmd = (c: Command): Result => ({ id: c.id, label: c.label, keys: c.keys, run: c.run });
  if (commandMode) {
    const found = commands.filter((c) => has(c.label, q)).map(cmd);
    return [{ title: t("palette.commands"), results: found }];
  }
  if (q === "") {
    return recent.length > 0 ? [{ title: t("palette.recent"), results: recent.map((r) => ({ id: r.route, label: r.label, sub: r.sub, route: r.route, recent: r })) }] : [];
  }
  const groups: Group[] = [];
  const screens = manifest.sections.flatMap((s) =>
    s.items
      .filter((i) => has(i.label, q))
      .map((i) => {
        const recentItem: RecentItem = { kind: "screen", label: i.label, route: i.route, sub: s.label };
        return { id: i.route, label: i.label, sub: s.label, route: i.route, recent: recentItem };
      }),
  );
  if (screens.length > 0) groups.push({ title: t("palette.screens"), results: screens });
  const matching = commands.filter((c) => has(c.label, q)).map(cmd);
  if (matching.length > 0) groups.push({ title: t("palette.commands"), results: matching });
  types.forEach((type, i) => {
    const rows = (docs[i]?.data ?? []).filter((r) => r.id !== "" && r.status !== "missing").slice(0, PER_TYPE);
    if (rows.length === 0) return;
    const col = manifest.collections[type]!;
    const plural = pluralText(col);
    groups.push({
      title: plural,
      results: rows.map((r) => {
        const route = `/c/${type}/${r.id}`;
        const label = r.title || t("list.untitled");
        return { id: route, label, sub: r.address || r.slug, route, recent: { kind: "doc", label, route, sub: plural } };
      }),
    });
  });
  return groups;
}
