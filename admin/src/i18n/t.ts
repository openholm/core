import en from "./en.json";

const messages: Record<string, string> = { ...en };

// The installation's product name; empty: the dictionary's "brand.name" (Openholm).
let productName = "";

// Sets the name {product} reads as in every text; the installation brand supplies it.
export function setProductName(name: string): void {
  productName = name;
}

// Adds strings the modules ship (the manifest's "strings"); their keys carry the module prefix, and a core key
// is never replaced.
export function addMessages(more: Record<string, string>) {
  for (const [key, value] of Object.entries(more)) {
    if (!Object.hasOwn(en, key)) messages[key] = value;
  }
}

// The string of key when there is one, else fallback (a schema's own title, or a core text): no warning, since
// a key the modules do not ship is expected.
export function tOr(key: unknown, fallback: string): string {
  return typeof key === "string" && key !== "" && Object.hasOwn(messages, key) ? messages[key]! : fallback;
}

// Looks a string up by key; {name} placeholders take their value from vars. {product} needs no var: it is the
// installation's product name unless the caller passes one.
// A missing key returns the key itself and warns in dev.
export function t(key: string, vars?: Record<string, string | number>): string {
  // Own keys only: "constructor" and the like are not strings of the dictionary.
  const message = Object.hasOwn(messages, key) ? messages[key] : undefined;
  if (message === undefined) {
    if (import.meta.env.DEV) console.warn(`i18n: missing key "${key}"`);
    return key;
  }
  return message.replace(/\{(\w+)\}/g, (whole, name: string) => {
    const value = vars?.[name] ?? (name === "product" ? productName || messages["brand.name"] : undefined);
    return value === undefined ? whole : String(value);
  });
}
