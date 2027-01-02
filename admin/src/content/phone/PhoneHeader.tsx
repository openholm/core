import { ArrowLeft, Clock } from "lucide-react";
import type { ReactNode } from "react";
import { useState } from "react";
import { Link } from "react-router";
import { t } from "../../i18n/t";
import { Button, IconButton, Menu, Modal } from "../../ui";
import type { MenuItem } from "../../ui";
import type { PageActions, ReadyNoticeProps } from "../EditorHeader";
import type { PublishMenuProps } from "../PublishMenu";
import { PublishNote, publishItems } from "../PublishMenu";
import styles from "./phone.module.css";

// The top of a screen that has nothing but a way back (a document that is loading, failed or is not there).
export function PhoneBack({ to, children }: { to: string; children?: ReactNode }) {
  return (
    <header className={styles.bar}>
      <Link to={to} replace aria-label={t("nav.back")} className={styles.back}>
        <ArrowLeft size={20} aria-hidden="true" />
      </Link>
      {children}
    </header>
  );
}

export interface PhoneHeaderProps {
  // The document list.
  back: string;
  indicator?: ReactNode;
  // Bold, Italic and Link while text is selected: they take the place of the save state.
  format?: ReactNode;
  // "+", while the text has the focus and none of it is selected.
  plus?: ReactNode;
  // Undo, while the text has the focus.
  undo?: ReactNode;
  // The language chips, on top of the ⋯ sheet.
  languages?: ReactNode;
  onPreview?: () => void;
  onDetails: () => void;
  // The page details have an SEO section.
  seo: boolean;
  publish?: PublishMenuProps;
  ready?: ReadyNoticeProps;
  // Something may hold publishing back (known problems, a photo still uploading): it is told, or go runs.
  onHold?: (go: () => void) => void;
  save?: { loading: boolean; onSave: () => void };
  actions: PageActions;
}

// The document's header on a phone: back, the save state, Publish; everything else is in ⋯.
export function PhoneHeader({ back, indicator, format, plus, undo, languages, onPreview, onDetails, seo, publish, ready, onHold, save, actions }: PhoneHeaderProps) {
  const [inner, setInner] = useState(false);
  const noting = publish?.noting ?? inner;
  const setNoting = (open: boolean) => {
    setInner(open);
    publish?.onNotingChange?.(open);
  };

  const held = (go: () => void) => (onHold ? onHold(go) : go());
  const publishNow = () => held(() => publish?.onPublish(undefined));
  const menu: MenuItem[] = [];
  const add = (id: string, label: string, onSelect: (() => void) | undefined, danger = false) => onSelect && menu.push({ id, label, onSelect, danger });
  const pub = publish ? publishItems({ ...publish, onPublish: publishNow }, () => held(() => setNoting(true))) : [];
  const fromPublish = (...ids: string[]) => menu.push(...ids.flatMap((id) => pub.filter((i) => i.id === id)));
  add("preview", t("preview.mode.preview"), onPreview);
  add("details", t(seo ? "editor.detailsSeo" : "doc.panel"), onDetails);
  add("share", t("editor.sharePreview"), actions.onShare);
  fromPublish("now", "schedule", "unschedule", "note");
  add("history", t("doc.history"), actions.onHistory);
  add("discard", t("editor.discardChanges"), actions.onDiscard);
  fromPublish("unpublish");
  add("delete", t("list.moveToTrash"), actions.onDelete, true);

  return (
    <PhoneBack to={back}>
      {format ?? <span className={styles.state}>{indicator}</span>}
      {plus}
      {undo}
      {publish &&
        (publish.scheduled !== undefined ? (
          <IconButton
            variant="secondary"
            label={t("editor.scheduled", { when: publish.scheduled })}
            icon={<Clock size={18} />}
            disabled={!publish.onSchedule || publish.loading}
            onClick={publish.onSchedule}
          />
        ) : (
          <Button variant="primary" loading={publish.loading} disabled={publish.disabled} onClick={publishNow}>
            {t("editor.publish")}
          </Button>
        ))}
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
      <Menu label={t("editor.menu")} items={menu} header={languages && <div className={styles.languages}>{languages}</div>} />
      {publish && (
        <Modal open={noting} title={t("editor.publishPopover")} onClose={() => setNoting(false)}>
          <PublishNote
            onPublish={(note) => {
              setNoting(false);
              publish.onPublish(note);
            }}
          />
        </Modal>
      )}
    </PhoneBack>
  );
}
