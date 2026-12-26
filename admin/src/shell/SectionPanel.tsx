import { ArrowLeft, Clock, FileText, Plus, Trash2 } from "lucide-react";
import type { ReactNode } from "react";
import { useEffect, useRef } from "react";
import { Link, NavLink, useLocation, useNavigate } from "react-router";
import { labelText } from "../content/labels";
import { t, tOr } from "../i18n/t";
import { Menu } from "../ui";
import { lastMainPath } from "./lastMainPath";
import { SavedViews } from "./SavedViews";
import type { Manifest } from "./context";
import { itemIcon } from "./itemIcons";
import { editedUnder, SETTINGS } from "./railModel";
import type { Item, RailEntry, Sections } from "./railModel";
import { mayCreate } from "../content/mayCreate";
import styles from "./Shell.module.css";

interface Props {
  manifest: Manifest;
  entry: RailEntry;
  siteName: string;
  // The element screens draw into (PanelContent).
  slotRef?: (el: HTMLElement | null) => void;
  overlay: boolean;
  // Drawn inside the section sheet of a phone: no frame of its own, no Back, no way to make a document. The one item of a
  // section shows too, unless the screen fills the slot.
  phone?: boolean;
  filled?: boolean;
  // The site and the working language (the saved views' counts).
  site?: number;
  lang?: string;
}

// The section panel (232px) of the rail entry that is active: Content with its groups, settings mode, or
// what the screen puts into the slot (Inbox). Nothing here is hard-coded: the items and groups come from the manifest.
export function SectionPanel({ manifest, entry, siteName, slotRef, overlay, phone = false, filled = false, site, lang = "" }: Props) {
  const settingsMode = entry.id === SETTINGS;
  const label = settingsMode ? t("nav.settings") : entry.label;

  // The mode switch unmounts the link that held focus; put focus back inside the panel (the Back link, or the first
  // link when Back is hidden; in main mode the active link, else the first). Not on the first render.
  const navRef = useRef<HTMLElement>(null);
  const prevMode = useRef<boolean | undefined>(undefined);
  useEffect(() => {
    const before = prevMode.current;
    prevMode.current = settingsMode;
    if (before === undefined || before === settingsMode) return;
    const active = document.activeElement;
    if (active !== null && active !== document.body) return;
    const nav = navRef.current;
    const target = settingsMode
      ? (nav?.querySelector<HTMLElement>("[data-sidebar-back]") ?? nav?.querySelector<HTMLElement>("a"))
      : (nav?.querySelector<HTMLElement>('a[aria-current="page"]') ?? nav?.querySelector<HTMLElement>("a"));
    target?.focus();
  }, [settingsMode]);

  const Frame = phone ? "div" : "aside";
  return (
    <Frame aria-label={phone ? undefined : t("nav.panel", { section: label })} className={phone ? styles.phonePanel : `${styles.panel} ${overlay ? styles.overlay : ""}`}>
      {settingsMode ? (
        <SettingsNav navRef={navRef} sections={manifest.sections} siteName={siteName} back={!phone} />
      ) : entry.id === "content" ? (
        <ContentNav navRef={navRef} manifest={manifest} entry={entry} site={site} lang={lang} create={!phone} />
      ) : (
        (entry.items.length > 1 || (phone && !filled)) && (
          <nav ref={navRef} aria-label={entry.label} className={styles.nav}>
            <ItemList items={entry.items} />
          </nav>
        )
      )}
      <div ref={slotRef} className={styles.slot} />
    </Frame>
  );
}

function ContentNav({
  navRef,
  manifest,
  entry,
  site,
  lang,
  create,
}: {
  navRef: React.RefObject<HTMLElement | null>;
  manifest: Manifest;
  entry: RailEntry;
  site?: number;
  lang: string;
  // "+" in the head: makes a document.
  create: boolean;
}) {
  const navigate = useNavigate();
  // "+": the types the person may create, in the menu's order; a vocabulary's terms are made on its own list.
  const creatable = entry.items.flatMap((it) => {
    const type = it.route.startsWith("/c/") ? it.route.slice(3) : "";
    const c = manifest.collections[type];
    return c && mayCreate(c, manifest.site) && c.kind !== "taxonomy" ? [{ id: type, label: labelText(c, "new", "list.new"), onSelect: () => void navigate(`/c/${type}/new`) }] : [];
  });
  // Types by module: a module's group sits between Types and Workflow. An item naming a group the manifest
  // does not list shows in Types.
  const declared = entry.groups ?? [];
  const groupOf = (i: Item) => (i.group === "workflow" || i.group === "footer" || declared.some((g) => g.id === i.group) ? i.group! : "types");
  const inGroup = (g: string) => entry.items.filter((i) => groupOf(i) === g);
  const types = inGroup("types");
  const workflow = inGroup("workflow");
  const footer = inGroup("footer");
  const doc = <FileText size={16} aria-hidden="true" />;
  return (
    <nav ref={navRef} aria-label={entry.label} className={styles.nav}>
      <div className={styles.panelHead}>
        <span className={styles.panelTitle}>{entry.label}</span>
        {create && creatable.length > 0 && <Menu label={t("nav.newDocument")} trigger={<Plus size={16} aria-hidden="true" />} items={creatable} align="end" />}
      </div>
      {types.length > 0 && <Group title={t("nav.group.types")} items={types} icon={doc} />}
      {declared.map((g) => {
        const items = inGroup(g.id);
        return items.length > 0 && <Group key={g.id} title={g.label} items={items} icon={doc} />;
      })}
      {workflow.length > 0 && <Group title={t("nav.group.workflow")} items={workflow} icon={<Clock size={16} aria-hidden="true" />} />}
      {site !== undefined && <SavedViews manifest={manifest} site={site} lang={lang} />}
      {footer.length > 0 && (
        <div className={styles.footer}>
          <ItemList items={footer} icon={<Trash2 size={16} aria-hidden="true" />} />
        </div>
      )}
    </nav>
  );
}

function Group({ title, items, icon }: { title: string; items: Item[]; icon: ReactNode }) {
  return (
    <section className={styles.section}>
      <h2 className={styles.sectionLabel}>{title}</h2>
      <ItemList items={items} icon={icon} />
    </section>
  );
}

// Settings mode (dc88912): Back, the site's sections and the workspace's.
function SettingsNav({ navRef, sections, siteName, back }: { navRef: React.RefObject<HTMLElement | null>; sections: Sections; siteName: string; back: boolean }) {
  const filled = sections.filter((s) => s.items.length > 0);
  const main = filled.filter((s) => s.area === "main");
  const site = filled.filter((s) => s.area === "site");
  const workspace = filled.filter((s) => s.area === "workspace");
  return (
    <nav ref={navRef} aria-label={t("nav.settings")} className={styles.nav}>
      {back && main.length > 0 && (
        <Link to={lastMainPath() ?? "/"} className={styles.item} data-sidebar-back="">
          <ArrowLeft size={16} aria-hidden="true" className={styles.entryIcon} />
          {t("nav.back")}
        </Link>
      )}
      {site.length > 0 && (
        <div className={styles.block}>
          <h2 className={styles.blockLabel}>{t("nav.siteBlock", { site: siteName })}</h2>
          {site.map((section) => (
            <section key={section.id} className={styles.section}>
              <h3 className={styles.sectionLabel}>{section.label}</h3>
              <ItemList items={section.items} />
            </section>
          ))}
        </div>
      )}
      {workspace.length > 0 && (
        <div className={styles.block}>
          <h2 className={styles.blockLabel}>{t("nav.workspaceBlock")}</h2>
          {/* The workspace block has one section; its label would repeat the heading. */}
          <ItemList items={workspace.flatMap((s) => s.items)} />
        </div>
      )}
    </nav>
  );
}

function ItemList({ items, icon }: { items: Item[]; icon?: ReactNode }) {
  return (
    <ul className={styles.items}>
      {items.map((item) => (
        <li key={item.id} className={styles.itemRow}>
          <ItemLine item={item} icon={icon} />
        </li>
      ))}
    </ul>
  );
}

function ItemLine({ item, icon: groupIcon }: { item: Item; icon?: ReactNode }) {
  const { pathname } = useLocation();
  // The item's own icon (its type names it) wins over its group's.
  const icon = itemIcon(item.icon) ?? groupIcon;
  return (
    <div className={styles.itemLine}>
      <NavLink to={item.route} className={({ isActive }) => `${styles.item} ${isActive || editedUnder(pathname, item.route) ? styles.active : ""}`}>
        {icon && <span className={styles.itemIcon}>{icon}</span>}
        {item.label}
      </NavLink>
      {/* A count that needs attention ("Media · Missing alt"): it opens the screen filtered to it. */}
      {item.badge && (
        <Link
          to={item.badge.route}
          className={styles.badge}
          aria-label={t("nav.badge", { item: item.label, badge: tOr(item.badge.label, item.badge.label), n: item.badge.count })}
          title={tOr(item.badge.label, item.badge.label)}
        >
          {item.badge.count}
        </Link>
      )}
    </div>
  );
}
