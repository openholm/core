// The media values of an entry's data with whether each has an alt text, as one string: two drafts with the same
// signature leave the library's Missing alt numbers as they were (typing on in a filled alt changes nothing there).
// A media value is an object with "id" and "alt".
export function altSignature(data: unknown): string {
  const out: string[] = [];
  const walk = (v: unknown, path: string) => {
    if (Array.isArray(v)) {
      v.forEach((x, i) => walk(x, `${path}/${i}`));
      return;
    }
    if (v === null || typeof v !== "object") return;
    const o = v as Record<string, unknown>;
    if (typeof o.id === "string" && "alt" in o) out.push(`${path}=${o.id}:${typeof o.alt === "string" && o.alt.trim() !== "" ? "alt" : ""}`);
    for (const [k, x] of Object.entries(o)) walk(x, `${path}/${k}`);
  };
  walk(data, "");
  return out.join("\n");
}
