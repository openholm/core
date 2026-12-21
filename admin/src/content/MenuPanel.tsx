import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { api } from "../api/client";
import { ApiError, unwrap } from "../api/errors";
import type { components } from "../api/schema";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, InlineAlert, Select, Switch, TextField, useToast } from "../ui";
import { Section } from "./DocPanel";
import styles from "./MenuPanel.module.css";
import type { PanelState } from "./usePanel";

type Placement = components["schemas"]["EntryMenuOut"];
type Item = components["schemas"]["MenuItemOut"];

// Menus are at most three levels deep.
export const MENU_DEPTH = 3;

// The items this page may hang under: not its own item or anything below it, and only where the page with its own
// children still fits in MENU_DEPTH levels. Each comes with its level (1 = top).
export function parentChoices(items: Item[], own: number): { item: Item; depth: number }[] {
  const byId = new Map(items.map((i) => [i.id, i]));
  const depth = new Map<number, number>();
  const depthOf = (i: Item, seen = 0): number => {
    const known = depth.get(i.id);
    if (known !== undefined) return known;
    const parent = byId.get(i.parent);
    const d = parent && seen < items.length ? depthOf(parent, seen + 1) + 1 : 1;
    depth.set(i.id, d);
    return d;
  };
  const under = (i: Item, top: number): boolean => {
    for (let p: Item | undefined = i, n = 0; p && n <= items.length; p = byId.get(p.parent), n++) if (p.id === top) return true;
    return false;
  };
  const mine = byId.get(own);
  // Levels the page's own subtree takes below it.
  const below = mine ? Math.max(0, ...items.filter((i) => i.id !== own && under(i, own)).map((i) => depthOf(i) - depthOf(mine))) : 0;
  return items
    .filter((i) => !(mine && under(i, own)))
    .map((item) => ({ item, depth: depthOf(item) }))
    .filter(({ depth: d }) => d + 1 + below <= MENU_DEPTH);
}

export interface MenuPanelProps {
  type: string;
  entryId: string;
  // The entry's language: labels and titles are read in it.
  locale: string;
  // Placeholder of the label: the page title.
  title: string;
  state: PanelState;
}

// "Show in menu": puts this page in a menu of the theme, under a parent, with a label and weight. Menus have no
// drafts, so it saves live with its own button.
export function MenuPanel({ type, entryId, locale, title, state }: MenuPanelProps) {
  const { site, manifest } = useShell();
  const slots = manifest.menuSlots ?? [];
  const key = ["entry-menu", site.id, type, entryId] as const;
  const placement = useQuery({
    queryKey: key,
    queryFn: async () => unwrap(await api.GET("/sites/{site}/collections/{type}/entries/{id}/menu", { params: { path: { site: site.id, type, id: entryId } } })),
  });
  const data = placement.data;
  const slotLabel = data?.inMenu ? (slots.find((s) => s.slot === data.slot)?.label ?? t("doc.menu.notInTheme")) : null;
  return (
    <Section id="menu" title={t("doc.menu")} meta={slotLabel && <span className={styles.meta}>{slotLabel}</span>} state={state}>
      {placement.isError && <InlineAlert tone="error">{t("doc.menu.loadFailed")}</InlineAlert>}
      {data && <MenuForm key={JSON.stringify(data)} queryKey={key} initial={data} type={type} entryId={entryId} locale={locale} title={title} />}
    </Section>
  );
}

interface MenuFormProps {
  queryKey: readonly unknown[];
  initial: Placement;
  type: string;
  entryId: string;
  locale: string;
  title: string;
}

function MenuForm({ queryKey, initial, type, entryId, locale, title }: MenuFormProps) {
  const { site, manifest } = useShell();
  const client = useQueryClient();
  const toast = useToast();
  const slots = manifest.menuSlots ?? [];
  const [show, setShow] = useState(initial.inMenu);
  const [slot, setSlot] = useState(initial.inMenu ? initial.slot : (slots[0]?.slot ?? ""));
  const [parent, setParent] = useState(initial.inMenu ? initial.parent : 0);
  const [label, setLabel] = useState(initial.label);
  const [weight, setWeight] = useState(String(initial.weight));
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);

  const menuKey = ["menu", site.id, slot, locale] as const;
  const menu = useQuery({
    queryKey: menuKey,
    queryFn: async () => unwrap(await api.GET("/sites/{site}/menus/{slot}", { params: { path: { site: site.id, slot }, query: { locale } } })),
    enabled: show && slot !== "",
  });
  const own = initial.inMenu && initial.slot === slot ? initial.itemId : 0;
  const choices = parentChoices(menu.data?.items ?? [], own);
  const nameOf = (i: Item) => i.labels[locale] || i.title || i.url;
  const slotOptions = slots.map((s) => ({ value: s.slot, label: s.label }));
  if (initial.inMenu && !slots.some((s) => s.slot === initial.slot)) slotOptions.push({ value: initial.slot, label: t("doc.menu.notInTheme") });

  async function save() {
    // Empty is 0; anything else must be a whole number.
    const w = weight.trim() === "" ? 0 : Number(weight);
    if (show && !Number.isInteger(w)) {
      setErrors({ "/weight": t("doc.menu.weightInvalid") });
      return;
    }
    setBusy(true);
    setErrors({});
    const body = show ? { slot, parent, label: label.trim(), weight: w } : { slot: "" };
    try {
      const saved = unwrap(await api.PUT("/sites/{site}/collections/{type}/entries/{id}/menu", { params: { path: { site: site.id, type, id: entryId } }, body }));
      void client.invalidateQueries({ queryKey: ["menu", site.id] });
      client.setQueryData(queryKey, saved);
      toast.push({ message: t("doc.menu.saved"), tone: "success" });
    } catch (err) {
      const found: Record<string, string> = {};
      if (err instanceof ApiError && err.status === 422) for (const e of err.problem?.errors ?? []) if (e.location) found[e.location] = e.message ?? "";
      if (Object.keys(found).length > 0) setErrors(found);
      else toast.push({ message: t("doc.menu.failed"), tone: "error" });
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className={styles.form}>
      <Switch label={t("doc.menu.show")} checked={show} onChange={setShow} />
      {show && (
        <>
          <Select
            label={t("doc.menu.slot")}
            required
            options={slotOptions}
            value={slot}
            error={errors["/slot"]}
            onChange={(v) => {
              setSlot(v);
              setParent(0);
            }}
          />
          <Select
            label={t("doc.menu.parent")}
            placeholder={t("doc.menu.top")}
            options={choices.map(({ item, depth }) => ({ value: String(item.id), label: `${"— ".repeat(depth - 1)}${nameOf(item)}` }))}
            value={parent === 0 ? "" : String(parent)}
            error={errors["/parent"]}
            onChange={(v) => setParent(v === "" ? 0 : Number(v))}
          />
          <TextField label={t("doc.menu.label")} placeholder={title} value={label} error={errors["/label"]} onChange={(e) => setLabel(e.target.value)} />
          <TextField label={t("doc.menu.weight")} type="number" step={1} value={weight} error={errors["/weight"]} onChange={(e) => setWeight(e.target.value)} />
        </>
      )}
      <div className={styles.save}>
        <Button size="sm" loading={busy} disabled={show && slot === ""} onClick={() => void save()}>
          {t("doc.menu.save")}
        </Button>
      </div>
      <p className={styles.note}>{t("doc.menu.note")}</p>
    </div>
  );
}
