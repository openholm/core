import { blockData, blockId, blockType, isObject } from "../draft";

// The image blocks the canvas made for uploads that are still running. If the editor goes away before an upload
// ends, the block is saved empty; this list lets the next load of the page take such a block out again.
const KEY = "openholm.pendingUploads";
const KEEP = 100;

function read(): string[] {
  try {
    const list: unknown = JSON.parse(sessionStorage.getItem(KEY) ?? "[]");
    return Array.isArray(list) ? list.filter((id): id is string => typeof id === "string") : [];
  } catch {
    return [];
  }
}

function write(ids: string[]) {
  try {
    if (ids.length === 0) sessionStorage.removeItem(KEY);
    else sessionStorage.setItem(KEY, JSON.stringify(ids.slice(-KEEP)));
  } catch {
    // Storage may be unavailable; a stray empty block is then left for the author to remove.
  }
}

// An upload started for these blocks.
export function markPending(ids: string[]) {
  write([...read().filter((id) => !ids.includes(id)), ...ids]);
}

// The blocks got their file, or went away.
export function unmarkPending(ids: string[]) {
  const have = read();
  if (have.some((id) => ids.includes(id))) write(have.filter((id) => !ids.includes(id)));
}

// The blocks without the empty image blocks of an upload that never ended; dropped ids leave the list.
export function dropStalePlaceholders(blocks: unknown[]): unknown[] {
  const pending = read();
  if (pending.length === 0) return blocks;
  const stale = blocks.filter((b) => {
    const id = blockId(b);
    const data = blockData(b);
    return blockType(b) === "image" && id !== undefined && pending.includes(id) && isObject(data) && Object.keys(data).length === 0;
  });
  if (stale.length === 0) return blocks;
  unmarkPending(stale.map((b) => blockId(b)!));
  return blocks.filter((b) => !stale.includes(b));
}
