import type { Message } from "./api";

// tel: for a phone number as a person writes it: its digits and a leading "+"; null for a value with no digits.
export function telHref(value: string): string | null {
  const digits = value.replace(/\D/g, "");
  if (digits === "") return null;
  return `tel:${value.trim().startsWith("+") ? "+" : ""}${digits}`;
}

// mailto: for an e-mail address; whatever else the value holds is encoded, so it never adds a header to the letter.
export function mailHref(value: string): string | null {
  const address = value.trim();
  if (!/^[^\s@]+@\S+$/.test(address)) return null;
  return `mailto:${encodeURIComponent(address).replace(/%40/g, "@")}`;
}

// The number to call: the first field of type phone with a usable value.
export function phoneOf(m: Message): string | null {
  for (const f of m.fields) {
    const href = f.type === "phone" ? telHref(f.value) : null;
    if (href) return href;
  }
  return null;
}
