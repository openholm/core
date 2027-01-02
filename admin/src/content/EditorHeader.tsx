import { Columns2, ExternalLink, Images } from "lucide-react";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { t } from "../i18n/t";
import type { Mode } from "../preview/Stage";
import { ModeSwitch } from "../preview/Stage";
import { Button, IconButton, Menu, StatusPill } from "../ui";
import type { MenuItem, PublicationStatus } from "../ui";
import styles from "./EditorHeader.module.css";
import type { PublishMenuProps } from "./PublishMenu";
import { PublishMenu } from "./PublishMenu";

// The ⋯ menu, in this order; a missing one is not offered.
export interface PageActions {
  onShare?: () => void;
  onHistory?: () => void;
  onDiscard?: () => void;
  onDelete?: () => void;
}

// The "Ready to publish" button for an editor who cannot publish.
export interface ReadyNoticeProps {
  label: string;
  disabled: boolean;
  loading: boolean;
  onSend: () => void;
}

export interface EditorHeaderProps {
  // "Pages", linking to the list.
  collection: { label: string; to: string };
  title: string;
  // Missing for a page not created yet.
  status?: PublicationStatus;
  // A semantic chip beside the status: "Outdated" on a translation behind its source.
  badge?: ReactNode;
  indicator?: ReactNode;
  // The language chips; nothing on a single-language site.
  languages?: ReactNode;
  // A translation's side-by-side screen; undefined for an original.
  sideBySide?: string;
  mode?: { value: Mode; onChange: (m: Mode) => void };
  // "Open preview in new window", in Edit only.
  onOpenWindow?: () => void;
  // The media drawer's toggle; undefined without one.
  media?: { open: boolean; onToggle: () => void };
  // The Publish split button, Ready to publish notice, or Save for a new page.
  publish?: PublishMenuProps;
  ready?: ReadyNoticeProps;
  save?: { loading: boolean; onSave: () => void };
  actions: PageActions;
}

// The editor's header row: breadcrumbs, status, save state, languages, mode, publish and ⋯.
export function EditorHeader({ collection, title, status, badge, indicator, languages, sideBySide, mode, onOpenWindow, media, publish, ready, save, actions }: EditorHeaderProps) {
  const menu: MenuItem[] = [];
  const add = (id: string, label: string, onSelect: (() => void) | undefined, danger = false) => onSelect && menu.push({ id, label, onSelect, danger });
  add("share", t("editor.sharePreview"), actions.onShare);
  add("history", t("doc.history.open"), actions.onHistory);
  add("discard", t("editor.discardChanges"), actions.onDiscard);
  add("delete", t("list.moveToTrash"), actions.onDelete, true);
  return (
    <header className={styles.bar}>
      <nav aria-label={t("ui.breadcrumbs.label")} className={styles.crumbs}>
        <Link to={collection.to} className={styles.crumbLink}>
          {collection.label}
        </Link>
        <span aria-hidden="true">/</span>
        <span className={styles.crumbTitle} aria-current="page">
          {title}
        </span>
      </nav>
      {status && <StatusPill status={status} />}
      {badge}
      {indicator}
      <span className={styles.spacer} />
      {languages}
      {sideBySide && (
        <Link to={sideBySide} className={styles.sideBySide}>
          <Columns2 size={14} aria-hidden="true" />
          {t("editor.sideBySide")}
        </Link>
      )}
      {media && <IconButton label={t("media.drawer.title")} icon={<Images size={16} />} aria-pressed={media.open} onClick={media.onToggle} />}
      {mode && <ModeSwitch value={mode.value} onChange={mode.onChange} />}
      {mode?.value === "edit" && onOpenWindow && <IconButton label={t("editor.openWindow")} icon={<ExternalLink size={16} />} onClick={onOpenWindow} />}
      {publish && <PublishMenu {...publish} />}
      {ready && (
        <Button variant="primary" loading={ready.loading} disabled={ready.disabled} onClick={ready.onSend}>
          {ready.label}
        </Button>
      )}
      {save && (
        <Button variant="primary" loading={save.loading} onClick={save.onSave}>
          {t("editor.save")}
        </Button>
      )}
      {menu.length > 0 && <Menu label={t("editor.menu")} items={menu} />}
    </header>
  );
}
