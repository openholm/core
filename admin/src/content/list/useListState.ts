import { useCallback, useMemo } from "react";
import { useSearchParams } from "react-router";
import { readStored, writeStored } from "../../shell/storage";
import type { ListParams, Mode } from "./listParams";
import { readParams, writeParams } from "./listParams";

const modeKey = (type: string) => `openholm.list.mode.${type}`;

// The params a list URL shows, as useListState reads them: a URL without "mode" takes the browser's choice for the type.
export function currentParams(search: URLSearchParams, type: string, ctx: { locales: string[]; fields: string[] }) {
  const p = readParams(search, ctx);
  const stored = readStored(modeKey(type));
  if (!search.has("mode") && (stored === "cards" || stored === "table")) p.mode = stored;
  return p;
}

// What a content list shows, kept in the URL query (reload and Back keep it); Table/Cards is also kept per browser
// and type, and a URL without "mode" uses that. Any change but the page goes back to page 1.
export function useListState(type: string, ctx: { locales: string[]; fields: string[] }) {
  const [search, setSearch] = useSearchParams();
  const key = search.toString();
  const ctxKey = `${ctx.locales.join(",")}|${ctx.fields.join(",")}`;
  // ctx is read through ctxKey.
  const parsed = useMemo(() => currentParams(new URLSearchParams(key), type, ctx), [key, ctxKey, type]);
  const { page, view, ...params } = parsed;

  const go = useCallback(
    (p: ListParams, nextPage: number, nextView: number | null, replace = false) => {
      // A bare address first names the Table/Cards it shows, in place, so Back to it shows the same later.
      if (!replace && !new URLSearchParams(key).has("mode")) setSearch(writeParams(params, page, view), { replace: true });
      setSearch(writeParams(p, nextPage, nextView), { replace });
    },
    [setSearch, key, params, page, view],
  );

  // A change of what is shown: page 1, the applied view stays named (the panel shows it changed).
  const set = useCallback(
    (patch: Partial<ListParams>, opts: { replace?: boolean } = {}) => {
      if (patch.mode) writeStored(modeKey(type), patch.mode);
      go({ ...params, ...patch }, 1, view, opts.replace);
    },
    [go, params, view, type],
  );
  const setPage = useCallback((n: number) => go(params, n, view), [go, params, view]);
  // Applies a saved view (its params), or drops the name (null keeps what is shown).
  const setView = useCallback((id: number | null, p?: ListParams) => go(p ?? params, 1, id), [go, params]);
  const setMode = useCallback((mode: Mode) => set({ mode }), [set]);
  return { params, page, view, set, setPage, setView, setMode };
}
