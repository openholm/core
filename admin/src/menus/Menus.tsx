import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ListTree, Plus } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { api } from "../api/client";
import { ApiError, unwrap } from "../api/errors";
import { DocrefPicker } from "../content/canvas/DocrefPicker";
import { t } from "../i18n/t";
import area from "../settings/area.module.css";
import { PageHead } from "../settings/PageHead";
import type { SaveState } from "../settings/SaveBar";
import { SaveBar, useOnline, useSaveWhenOnline } from "../settings/SaveBar";
import { useShell } from "../shell/context";
import { useLeaveGuard } from "../shell/useLeaveGuard";
import { useSites } from "../sites/api";
import { Button, EmptyState, InlineAlert, Modal, Select, Skeleton, TextField, useConfirm, useToast } from "../ui";
import { usePhone } from "../ui/usePhone";
import styles from "./menus.module.css";
import type { RowView } from "./MenuTree";
import { MenuTree } from "./MenuTree";
import type { ItemOut, MenuOut, Node } from "./tree";
import { countChanges, nodesOf, remove, toItems } from "./tree";

const menuKey = (site: number, slot: string, locale: string) => ["menu", site, slot, locale] as const;

function useMenu(site: number, slot: string, locale: string, enabled = true) {
  return useQuery({
    queryKey: menuKey(site, slot, locale),
    queryFn: async () => unwrap(await api.GET("/sites/{site}/menus/{slot}", { params: { path: { site, slot }, query: { locale } } })),
    enabled,
    // The editor saves the whole menu, so it always starts from what is stored now.
    refetchOnMount: "always",
  });
}

// /menus (Content → Menus): the theme's menus, one at a time; labels per language; drag or the row menu to order
// and nest (at most 3 levels). Saving goes live; menus have no drafts.
export function Menus() {
  const { site, manifest } = useShell();
  const client = useQueryClient();
  const slots = manifest.menuSlots ?? [];
  // Stored menus the theme does not declare: reachable from here even when it declares none.
  const orphans = manifest.orphanedMenus ?? [];
  const [slot, setSlot] = useState(slots[0]?.slot);
  const [locale, setLocale] = useState(manifest.site.defaultLocale);
  const sites = useSites();
  // A hidden language leaves the pickers.
  const languages = sites.data?.find((s) => s.id === site.id)?.locales.filter((l) => !l.hidden).map((l) => l.code) ?? [manifest.site.defaultLocale];
  // Another menu is another editor: unsaved changes of this one would be lost, so ask first, as the leave guard does.
  const dirty = useRef(false);
  const { confirm, dialog } = useConfirm();
  const openSlot = async (next: string) => {
    if (next === slot) return;
    if (dirty.current) {
      const leave = await confirm({
        title: t("editor.leaveTitle"),
        message: t("editor.leaveBody"),
        confirmLabel: t("editor.leave"),
        cancelLabel: t("editor.stay"),
        destructive: true,
      });
      if (!leave) return;
    }
    dirty.current = false;
    setSlot(next);
  };

  const declared = slots.some((s) => s.slot === slot);
  const slotOptions = [
    ...slots.map((s) => ({ value: s.slot, label: s.label })),
    ...(slot && !declared ? [{ value: slot, label: `${slot} · ${t("menus.notInTheme")}` }] : []),
  ];

  return (
    <div className={area.page}>
      <PageHead
        crumb={t("area.crumbContent", { site: site.name })}
        title={t("menus.title")}
        actions={
          slot && (
            <>
              <div className={styles.picker}>
                <Select label={t("menus.slot")} required options={slotOptions} value={slot} onChange={(v) => void openSlot(v)} />
              </div>
              {languages.length > 1 && (
                <div className={styles.picker}>
                  <Select label={t("menus.locale")} required options={languages.map((c) => ({ value: c, label: c }))} value={locale} onChange={setLocale} />
                </div>
              )}
            </>
          )
        }
      />
      {slot ? (
        <SlotEditor
          key={slot}
          slot={slot}
          label={slotOptions.find((o) => o.value === slot)?.label ?? slot}
          declared={declared}
          locale={locale}
          onOpen={(v) => void openSlot(v)}
          onGone={() => {
            setSlot(slots[0]?.slot);
            void client.invalidateQueries({ queryKey: ["manifest", site.id] });
          }}
          onDirty={(d) => {
            dirty.current = d;
          }}
        />
      ) : (
        <>
          <EmptyState icon={<ListTree size={24} />} title={t("menus.noSlots.title")} description={t("menus.noSlots.body")} />
          {orphans.length > 0 && <Orphans list={orphans.map((o) => ({ slot: o }))} onOpen={(v) => void openSlot(v)} />}
        </>
      )}
      {dialog}
    </div>
  );
}

interface Draft {
  version: string;
  base: Node[];
  nodes: Node[];
}

interface SlotEditorProps {
  slot: string;
  label: string;
  declared: boolean;
  locale: string;
  onOpen: (slot: string) => void;
  // An emptied slot the theme does not declare no longer exists.
  onGone: () => void;
  // Whether the menu has unsaved changes.
  onDirty: (dirty: boolean) => void;
}

function SlotEditor({ slot, label, declared, locale, onOpen, onGone, onDirty }: SlotEditorProps) {
  const phone = usePhone();
  const { site, manifest } = useShell();
  const client = useQueryClient();
  const toast = useToast();
  const { confirm, dialog: confirmDialog } = useConfirm();
  const defaultLocale = manifest.site.defaultLocale;
  const base = useMenu(site.id, slot, defaultLocale);
  const shown = useMenu(site.id, slot, locale, locale !== defaultLocale);
  const viewData = locale === defaultLocale ? base.data : shown.data;

  const [draft, setDraft] = useState<Draft | null>(null);
  const [errors, setErrors] = useState<Record<number, string>>({});
  const [state, setState] = useState<SaveState>({ kind: "idle" });
  const [notice, setNotice] = useState<string | null>(null);
  const [picking, setPicking] = useState(false);
  const [editing, setEditing] = useState<Node | "link" | null>(null);
  const nextKey = useRef(-1);
  const online = useOnline();

  const start = (m: MenuOut) => {
    const nodes = nodesOf(m.items, defaultLocale);
    setDraft({ version: m.version, base: nodes, nodes });
    setErrors({});
    setState({ kind: "idle" });
  };
  // Starts from the menu as stored now, not from a cached copy.
  useEffect(() => {
    if (draft === null && base.data && base.isFetchedAfterMount) start(base.data);
  }, [draft, base.data, base.isFetchedAfterMount]);

  const changes = draft ? countChanges(draft.base, draft.nodes) : 0;
  const { dialog: leaveDialog } = useLeaveGuard(changes > 0);
  useEffect(() => {
    onDirty(changes > 0);
  }, [changes, onDirty]);
  // While a save is in flight the menu stays as sent: the answer replaces it.
  const saving = state.kind === "saving";

  const byId = new Map<number, ItemOut>((viewData?.items ?? []).map((i) => [i.id, i]));
  const view = (n: Node): RowView => {
    const it = byId.get(n.key);
    if (n.kind === "page") {
      return {
        label: n.labels[locale] || it?.title || n.title || t("menus.untitled"),
        href: it?.href ?? "",
        live: it ? it.live : true,
        external: false,
      };
    }
    return { label: n.labels[locale] || n.labels[defaultLocale] || t("menus.untitled"), href: n.url, live: true, external: /^https:\/\//.test(n.url) };
  };

  const edit = (nodes: Node[]) => {
    if (saving) return;
    setNotice(null);
    setDraft((d) => (d ? { ...d, nodes } : d));
    if (state.kind === "invalid" || state.kind === "failed") setState({ kind: "idle" });
  };

  async function save() {
    if (!draft) return;
    setState({ kind: "saving" });
    const items = toItems(draft.nodes);
    try {
      const out = unwrap(
        await api.PUT("/sites/{site}/menus/{slot}", {
          params: { path: { site: site.id, slot }, query: { locale: defaultLocale } },
          body: { version: draft.version, items },
        }),
      );
      client.setQueryData(menuKey(site.id, slot, defaultLocale), out);
      void client.invalidateQueries({ queryKey: ["menu", site.id], predicate: (q) => q.queryKey[3] !== defaultLocale || q.queryKey[2] !== slot });
      // "Show in menu" panels read the same items.
      void client.invalidateQueries({ queryKey: ["entry-menu", site.id] });
      toast.push({ message: t("menus.saved", { host: site.host }), tone: "success" });
      if (!declared && out.items.length === 0) onGone();
      else start(out);
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        setState({ kind: "conflict" });
      } else if (err instanceof ApiError && err.status === 422) {
        const found: Record<number, string> = {};
        for (const e of err.problem?.errors ?? []) {
          const i = Number(/^\/items\/(\d+)\//.exec(e.location ?? "")?.[1]);
          const key = items[i]?.id;
          if (key !== undefined && !(key in found)) found[key] = e.message ?? "";
        }
        setErrors(found);
        const first = draft.nodes.find((n) => n.key in found);
        setState({ kind: "invalid", count: Math.max(1, Object.keys(found).length), field: first ? view(first).label : label });
      } else {
        setState({ kind: "failed" });
      }
    }
  }
  const requestSave = useSaveWhenOnline(online, () => void save());

  async function reload() {
    const fresh = await base.refetch();
    if (fresh.data) start(fresh.data);
  }

  async function askDelete(n: Node) {
    const ok = await confirm({
      title: t("menus.deleteTitle", { label: view(n).label }),
      message: <p className={area.dialogText}>{t("menus.deleteBody")}</p>,
      confirmLabel: t("menus.deleteButton"),
      destructive: true,
    });
    if (ok && draft) edit(remove(draft.nodes, n.key));
  }

  if (base.isError && !draft) {
    return (
      <InlineAlert tone="error" action={<Button size="sm" onClick={() => void base.refetch()}>{t("common.retry")}</Button>}>
        {t("menus.loadFailed")}
      </InlineAlert>
    );
  }
  if (!draft) return <Skeleton height={160} />;

  const orphaned = (base.data?.orphaned ?? []).filter((o) => o.slot !== slot);
  return (
    <>
      {!declared && <InlineAlert tone="warning">{t("menus.orphanCurrent")}</InlineAlert>}
      {notice && <InlineAlert tone="warning">{notice}</InlineAlert>}
      {draft.nodes.length === 0 ? (
        <EmptyState icon={<ListTree size={24} />} title={t("menus.empty.title")} description={t("menus.empty.body")} />
      ) : (
        <MenuTree
          label={label}
          nodes={draft.nodes}
          locale={locale}
          view={view}
          errors={errors}
          onChange={edit}
          locked={saving}
          onTooDeep={() => setNotice(t("menus.tooDeep"))}
          onEdit={setEditing}
          onDelete={(n) => void askDelete(n)}
        />
      )}
      <div className={styles.adds}>
        <Button icon={<Plus size={16} />} disabled={saving} onClick={() => setPicking(true)}>
          {t("menus.addPage")}
        </Button>
        <Button icon={<Plus size={16} />} disabled={saving} onClick={() => setEditing("link")}>
          {t("menus.addLink")}
        </Button>
        {!phone && <span className={styles.hint}>{t("menus.dragHint")}</span>}
      </div>
      {orphaned.length > 0 && <Orphans list={orphaned.map((o) => ({ slot: o.slot, items: o.items.length }))} onOpen={onOpen} />}
      {(changes > 0 || state.kind !== "idle") && (
        <SaveBar
          what="menu"
          changes={changes}
          host={site.host}
          state={state}
          online={online}
          onDiscard={() => {
            setDraft({ ...draft, nodes: draft.base });
            setErrors({});
            setNotice(null);
            setState({ kind: "idle" });
          }}
          onSave={requestSave}
          onReload={() => void reload()}
        />
      )}
      <DocrefPicker
        open={picking}
        title={t("menus.pickTitle")}
        onClose={() => setPicking(false)}
        onRemove={() => setPicking(false)}
        onPick={(ref, title) => {
          setPicking(false);
          const key = nextKey.current--;
          edit([...draft.nodes, { key, parent: 0, kind: "page", type: ref.type, doc: ref.doc, url: "", labels: {}, hidden: false, title }]);
        }}
      />
      {editing && (
        <ItemDialog
          node={editing === "link" ? undefined : editing}
          locale={locale}
          placeholder={editing !== "link" && editing.kind === "page" ? byId.get(editing.key)?.title || editing.title : undefined}
          onClose={() => setEditing(null)}
          onDone={(n) => {
            setEditing(null);
            if (n.key === 0) edit([...draft.nodes, { ...n, key: nextKey.current-- }]);
            else edit(draft.nodes.map((x) => (x.key === n.key ? n : x)));
          }}
        />
      )}
      {confirmDialog}
      {leaveDialog}
    </>
  );
}

interface ItemDialogProps {
  // Undefined: a new link.
  node?: Node;
  locale: string;
  // A page item's label falls back to the page title.
  placeholder?: string;
  onClose: () => void;
  // A new link comes back with key 0.
  onDone: (node: Node) => void;
}

// Label in the chosen language, and a link's address. Applies to the menu being edited; Save makes it live.
function ItemDialog({ node, locale, placeholder, onClose, onDone }: ItemDialogProps) {
  const { manifest } = useShell();
  const isLink = !node || node.kind === "link";
  const [label, setLabel] = useState(node?.labels[locale] ?? "");
  const [url, setUrl] = useState(node?.url ?? "");
  const [errors, setErrors] = useState<{ label?: string; url?: string }>({});
  const formId = useId();

  function done() {
    const found: { label?: string; url?: string } = {};
    const u = url.trim();
    if (isLink && !(/^\/(?![/\\])\S*$/.test(u) || /^https:\/\/[^\s/]+\S*$/.test(u))) found.url = t("menus.addressInvalid");
    if (isLink && label.trim() === "" && !Object.values(node?.labels ?? {}).some((l) => l.trim() !== "")) found.label = t("menus.labelRequired");
    setErrors(found);
    if (Object.keys(found).length > 0) return;
    const labels = { ...(node?.labels ?? {}) };
    if (label.trim() === "") delete labels[locale];
    else labels[locale] = label.trim();
    onDone({ key: 0, parent: 0, kind: "link", type: "", doc: "", hidden: false, ...node, labels, url: isLink ? u : "" });
  }

  return (
    <Modal
      open
      title={node ? t("menus.editTitle", { label: node.labels[locale] || placeholder || node.url }) : t("menus.linkTitle")}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>{t("ui.cancel")}</Button>
          <Button type="submit" form={formId} variant="primary">
            {node ? t("menus.apply") : t("menus.add")}
          </Button>
        </>
      }
    >
      <form
        id={formId}
        className={area.dialogBody}
        onSubmit={(e) => {
          e.preventDefault();
          done();
        }}
      >
        <TextField
          label={t("menus.label", { locale })}
          value={label}
          maxLength={200}
          placeholder={placeholder}
          hint={isLink ? undefined : t("menus.labelPageHint")}
          error={errors.label}
          onChange={(e) => setLabel(e.target.value)}
        />
        {isLink && (
          <TextField
            label={t("menus.address")}
            value={url}
            maxLength={2000}
            spellCheck={false}
            hint={manifest.site.urlMode === "prefixed" ? `${t("menus.addressHint")} ${t("menus.addressPrefixedHint", { locale: manifest.site.defaultLocale })}` : t("menus.addressHint")}
            error={errors.url}
            onChange={(e) => setUrl(e.target.value)}
          />
        )}
      </form>
    </Modal>
  );
}

// The menus kept from a theme that is gone (Not in this theme): each with its item count when known, and Open.
function Orphans({ list, onOpen }: { list: { slot: string; items?: number }[]; onOpen: (slot: string) => void }) {
  return (
    <section className={area.sec} aria-labelledby="menus-orphaned">
      <div className={area.secHead}>
        <h2 id="menus-orphaned" className={area.secTitle}>
          {t("menus.notInTheme")}
        </h2>
      </div>
      <div className={area.secBody}>
        <p className={area.note}>{t("menus.notInThemeBody")}</p>
        <ul className={styles.orphans}>
          {list.map((o) => (
            <li key={o.slot} className={styles.orphan}>
              <span className={styles.orphanName}>{o.slot}</span>
              {o.items !== undefined && (
                <span className={styles.muted}>{o.items === 1 ? t("menus.orphanItems.one") : t("menus.orphanItems.other", { n: o.items })}</span>
              )}
              <Button size="sm" onClick={() => onOpen(o.slot)}>
                {t("menus.open")}
              </Button>
            </li>
          ))}
        </ul>
      </div>
    </section>
  );
}
