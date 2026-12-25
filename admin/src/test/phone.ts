import { act } from "@testing-library/react";
import { afterEach } from "vitest";

// jsdom has no matchMedia. setPhone gives the window one that answers width queries as a 390 px (or a 1280 px) wide
// screen would, and tells its listeners when the width changes.
interface Entry {
  query: string;
  listeners: Set<(e: MediaQueryListEvent) => void>;
}

let width = 1280;
const entries = new Set<Entry>();

function matches(query: string): boolean {
  const max = /\(max-width:\s*(\d+)px\)/.exec(query);
  const min = /\(min-width:\s*(\d+)px\)/.exec(query);
  if (!max && !min) return false;
  return (!max || width <= Number(max[1])) && (!min || width >= Number(min[1]));
}

function matchMedia(query: string): MediaQueryList {
  const entry: Entry = { query, listeners: new Set() };
  entries.add(entry);
  return {
    media: query,
    get matches() {
      return matches(query);
    },
    onchange: null,
    addEventListener: (_type: string, l: (e: MediaQueryListEvent) => void) => entry.listeners.add(l),
    removeEventListener: (_type: string, l: (e: MediaQueryListEvent) => void) => entry.listeners.delete(l),
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
  } as unknown as MediaQueryList;
}

export function setPhone(on: boolean): void {
  window.matchMedia = matchMedia;
  act(() => {
    const before = [...entries].map((e) => matches(e.query));
    width = on ? 390 : 1280;
    [...entries].forEach((e, i) => {
      const now = matches(e.query);
      if (now !== before[i]) for (const l of e.listeners) l({ matches: now, media: e.query } as MediaQueryListEvent);
    });
  });
}

export function resetPhone(): void {
  entries.clear();
  width = 1280;
  delete (window as { matchMedia?: unknown }).matchMedia;
}

afterEach(resetPhone);
