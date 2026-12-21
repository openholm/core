import { useCallback, useState } from "react";
import { readStored, writeStored } from "./storage";

export type Theme = "light" | "dark" | "system";
export const THEME_KEY = "openholm.theme";
export const THEMES: Theme[] = ["light", "dark", "system"];

function isTheme(value: string | null): value is Theme {
  return value !== null && (THEMES as string[]).includes(value);
}

export function storedTheme(): Theme {
  const value = readStored(THEME_KEY);
  return isTheme(value) ? value : "system";
}

function apply(theme: Theme) {
  document.documentElement.dataset.theme = theme;
}

// Called from main.tsx before React renders; the CSP forbids an inline script in index.html.
export function applyStoredTheme(): void {
  try {
    apply(storedTheme());
  } catch {
    // Without it the page keeps the index.html default (system).
  }
}

export function useTheme(): [Theme, (theme: Theme) => void] {
  const [theme, set] = useState<Theme>(storedTheme);
  const choose = useCallback((next: Theme) => {
    set(next);
    writeStored(THEME_KEY, next);
    apply(next);
  }, []);
  return [theme, choose];
}
