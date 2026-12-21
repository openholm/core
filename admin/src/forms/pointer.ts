// JSON Pointer helpers (RFC 6901) for form paths and server error locations.

export function escapeToken(token: string | number): string {
  return String(token).replaceAll("~", "~0").replaceAll("/", "~1");
}

export function unescapeToken(token: string): string {
  return token.replaceAll("~1", "/").replaceAll("~0", "~");
}

// Appends one key or index to a pointer; "" is the document root.
export function child(pointer: string, token: string | number): string {
  return `${pointer}/${escapeToken(token)}`;
}

// Splits "#/a/b" or "/a/b" into decoded tokens; "#" and "" give none. Null for a malformed %-escape.
export function tokens(pointer: string): string[] | null {
  let path = pointer;
  if (pointer.startsWith("#")) {
    try {
      path = decodeURIComponent(pointer.slice(1));
    } catch {
      return null;
    }
  }
  if (path === "") return [];
  return path.slice(1).split("/").map(unescapeToken);
}
