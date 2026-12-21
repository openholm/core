import { createContext, useContext, useEffect } from "react";

// The tabs bar's setter for the active document's ● (unsaved or failed save); the editor reports through it.
export const TabUnsavedContext = createContext<((on: boolean) => void) | null>(null);

// Reports whether the open document holds work not saved yet; false again when the editor goes. A no-op outside the
// shell (a screen rendered on its own in a test).
export function useTabUnsaved(on: boolean): void {
  const set = useContext(TabUnsavedContext);
  useEffect(() => {
    set?.(on);
  }, [set, on]);
  useEffect(() => () => set?.(false), [set]);
}
