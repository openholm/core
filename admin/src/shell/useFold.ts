import { useCallback, useEffect, useMemo, useState } from "react";
import { readStored, writeStored } from "./storage";

const KEY = "openholm.panel.folded";
const NARROW = "(max-width: 1099px)";

// A document in the editor: new, open, its history or its side-by-side translation.
const EDITOR = /^\/c\/[^/]+\/[^/]+(\/(history|translate))?$/;
export const isEditorPath = (path: string) => EDITOR.test(path);

function useNarrow(): boolean {
  const query = useMemo(() => (typeof window.matchMedia === "function" ? window.matchMedia(NARROW) : undefined), []);
  const [narrow, setNarrow] = useState(query?.matches ?? false);
  useEffect(() => {
    if (!query) return;
    const on = () => setNarrow(query.matches);
    query.addEventListener("change", on);
    return () => query.removeEventListener("change", on);
  }, [query]);
  return narrow;
}

// Whether the section panel is folded (IA: "folds away when a document opens · ⌘\"). A document starts folded each
// time one opens; elsewhere the person's choice is kept in the browser. Below 1100px (narrow) the panel starts folded
// and unfolds over the content (overlay), also from the active rail entry.
export function useFold(path: string): { folded: boolean; toggle: () => void; overlay: boolean; narrow: boolean } {
  const narrow = useNarrow();
  const editor = isEditorPath(path);
  const [doc, setDoc] = useState({ path: "", open: false });
  const [stored, setStored] = useState(() => readStored(KEY) === "1");
  const [narrowOpen, setNarrowOpen] = useState(false);

  // Leaving one screen for another closes the overlay.
  useEffect(() => setNarrowOpen(false), [path]);

  const docOpen = doc.path === path && doc.open;
  const folded = editor ? !docOpen : narrow ? !narrowOpen : stored;

  const toggle = useCallback(() => {
    if (editor) {
      setDoc({ path, open: !docOpen });
    } else if (narrow) {
      setNarrowOpen((o) => !o);
    } else {
      setStored((s) => {
        writeStored(KEY, s ? "0" : "1");
        return !s;
      });
    }
  }, [editor, narrow, path, docOpen]);

  return { folded, toggle, overlay: narrow && !folded, narrow };
}
