import { t, tOr } from "../i18n/t";
import type { Manifest } from "../shell/context";

type Collection = Manifest["collections"][string];
type Labels = Collection["labels"];

// The text naming a collection on the generic screens: the module's string its label key names, else the
// core's generic text (fallback is a core key).
export function labelText(collection: Collection, which: keyof Labels, fallback: string): string {
  return tOr(collection.labels?.[which], t(fallback));
}

// The list heading: the plural label, else the collection's own label.
export function pluralText(collection: Pick<Collection, "label" | "labels">): string {
  return tOr(collection.labels?.plural, collection.label);
}

// {item} / {Item} of the core strings that name one entry ("Delete this {item}?"): the singular label, else "entry".
export function itemVars(collection: Pick<Collection, "labels">): { item: string; Item: string } {
  const one = tOr(collection.labels?.singular, t("list.item"));
  return { item: one.toLowerCase(), Item: one.charAt(0).toUpperCase() + one.slice(1) };
}

// The list screen of a collection, the route of its menu item: /t/<type> for the terms of a vocabulary, else /c/<type>.
export function listPathOf(type: string, collection: Pick<Collection, "kind">): string {
  return collection.kind === "taxonomy" ? `/t/${type}` : `/c/${type}`;
}
