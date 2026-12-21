const KEY = "openholm.sidebar.back";

// Only an in-app path: one leading slash, not "//host" or "/\host" (a link to those leaves the admin).
const isLocalPath = (path: string) => /^\/(?![\/\\])/.test(path);

// The last screen shown in the sidebar's main mode; "Back" in settings mode returns to it.
// sessionStorage can throw (blocked, private mode); the sidebar then falls back to "/".
export function rememberMainPath(path: string): void {
  if (!isLocalPath(path)) return;
  try {
    window.sessionStorage.setItem(KEY, path);
  } catch {
    // Ignored: Back then goes to "/".
  }
}

export function lastMainPath(): string | null {
  try {
    const path = window.sessionStorage.getItem(KEY);
    return path !== null && isLocalPath(path) ? path : null;
  } catch {
    return null;
  }
}
