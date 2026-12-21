import { Check, ChevronLeft, ChevronRight, Download, ExternalLink, Eye, EyeOff, FileImage, Link2, RefreshCw, Trash2, X } from "lucide-react";
import { useRef, useState } from "react";
import { formatTime } from "../content/format";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import type { MenuItem } from "../ui";
import { Button, IconButton, Menu } from "../ui";
import type { MediaItem, MediaKind } from "./api";
import { DeleteBlocked } from "./DeleteBlocked";
import { rawUrl, usePresets, useUses } from "./drawerApi";
import { altWordOf } from "./drawerFormat";
import { FileDetails } from "./FileDetails";
import { FilePreview } from "./FilePreview";
import { FileTexts } from "./FileTexts";
import { Refusals } from "./Refusal";
import { ReplaceSheet } from "./ReplaceSheet";
import { useFileActions } from "./useFileActions";
import type { VideoMeta } from "./VideoPreview";
import { WhereUsed } from "./WhereUsed";
import styles from "./drawer.module.css";

// What a replacement may be (same kind; an image may change format).
const ACCEPT_OF: Record<MediaKind, string> = {
  image: "image/jpeg,image/png,image/webp",
  gif: "image/gif",
  svg: "image/svg+xml",
  pdf: "application/pdf",
  video: "video/mp4",
};

export interface DrawerNav {
  // "2 of 248", "Left the filter".
  pos: string;
  canPrev: boolean;
  canNext: boolean;
  prev: () => void;
  next: () => void;
}

export interface FileViewProps {
  item: MediaItem;
  nav: DrawerNav;
  onOpen: (pid: string) => void;
  // Close (waits for saves) and gone (the file went to the trash: closes at once).
  onClose: () => void;
  onGone: () => void;
}

// One file in the drawer: the header's actions, the preview on the left, the facts, Where used and the file's own
// texts on the right, and the replace and delete sheets.
export function FileView({ item, nav, onOpen, onClose, onGone }: FileViewProps) {
  const { me, site, manifest } = useShell();
  const canManage = manifest.permissions.includes("media.manage");
  const canUpload = manifest.permissions.includes("media.upload");
  const presets = usePresets(site.id);
  const uses = useUses(site.id, item.pid);
  const locales = presets.data?.locales ?? [manifest.site.defaultLocale];
  const origin = presets.data?.origin ?? "";
  const word = altWordOf(item.kind);
  const chooser = useRef<HTMLInputElement>(null);
  const whereRef = useRef<HTMLHeadingElement>(null);
  const [saved, setSaved] = useState("");
  const [video, setVideo] = useState<VideoMeta>();
  const onSaved = () => setSaved(formatTime(new Date()));
  const actions = useFileActions({
    site: site.id,
    item,
    origin,
    onSaved,
    onGone,
    onShowUses: () => {
      whereRef.current?.scrollIntoView?.({ block: "start", behavior: "smooth" });
      whereRef.current?.focus();
    },
  });

  const more: MenuItem[] = [{ id: "open", label: t("media.file.openTab"), icon: <ExternalLink size={16} />, onSelect: actions.openTab }];
  if (canManage) {
    more.push(
      item.hidden
        ? { id: "show", label: t("media.file.show"), icon: <Eye size={16} />, onSelect: () => actions.setHidden(false) }
        : { id: "hide", label: t("media.file.hide"), icon: <EyeOff size={16} />, onSelect: () => actions.setHidden(true) },
      { id: "delete", label: t("media.lib.bulk.delete"), icon: <Trash2 size={16} />, danger: true, separator: true, onSelect: actions.remove },
    );
  }

  return (
    <>
      <header className={styles.head}>
        <IconButton label={t("media.file.prev")} aria-keyshortcuts="ArrowLeft" icon={<ChevronLeft size={16} />} disabled={!nav.canPrev} onClick={nav.prev} />
        <IconButton label={t("media.file.next")} aria-keyshortcuts="ArrowRight" icon={<ChevronRight size={16} />} disabled={!nav.canNext} onClick={nav.next} />
        {nav.pos && <span className={styles.pos}>{nav.pos}</span>}
        <h2 className={styles.fname} title={item.name}>
          <FileImage size={14} aria-hidden="true" />
          <span>{item.name}</span>
        </h2>
        {saved && (
          <span className={styles.saved}>
            <Check size={14} aria-hidden="true" />
            {t("media.file.saved", { time: saved })}
          </span>
        )}
        <Button variant="ghost" size="sm" icon={<Link2 size={16} />} onClick={actions.copy}>
          {t("media.file.copy")}
        </Button>
        <a className={styles.iconLink} href={rawUrl(site.id, item.pid)} download={item.name} aria-label={t("media.lib.bulk.download")} title={t("media.lib.bulk.download")}>
          <Download size={16} aria-hidden="true" />
        </a>
        {canManage && (
          <>
            <Button size="sm" icon={<RefreshCw size={16} />} onClick={() => chooser.current?.click()}>
              {t("media.field.replace")}
            </Button>
            <input
              ref={chooser}
              type="file"
              hidden
              accept={ACCEPT_OF[item.kind]}
              aria-label={t("media.file.replaceInput")}
              onChange={(e) => {
                const f = e.target.files?.[0];
                e.target.value = "";
                if (f) actions.pick(f);
              }}
            />
          </>
        )}
        <Menu label={t("media.file.more")} items={more} />
        <IconButton label={t("ui.close")} icon={<X size={16} />} onClick={onClose} />
      </header>
      {actions.refused.length > 0 && (
        <div className={styles.refused}>
          <Refusals list={actions.refused} onClose={actions.clearRefused} />
        </div>
      )}
      <div className={styles.body}>
        <div className={styles.left}>
          <FilePreview
            site={site.id}
            item={item}
            crops={presets.data?.fill ?? []}
            canManage={canManage}
            canPoster={canManage || item.createdBy === me.id}
            onFocal={(focal) => actions.patch({ focal })}
            onVideoMeta={setVideo}
            onSaved={onSaved}
          />
        </div>
        <div className={styles.right}>
          <section className={styles.sec} aria-label={t("media.file.details")}>
            <FileDetails
              site={site.id}
              item={item}
              origin={origin}
              video={video}
              canManage={canManage}
              onFolder={(folder) => actions.patch({ folder })}
              onNewFolder={actions.newFolder}
              onTags={(tags) => actions.patch({ tags })}
            />
          </section>
          <WhereUsed
            site={site.id}
            item={item}
            locales={locales}
            word={word}
            canUpload={canUpload}
            headingRef={whereRef}
            onSaved={onSaved}
            onOpenFile={onOpen}
          />
          <FileTexts item={item} locales={locales} word={word} canManage={canManage} unfilled={actions.unfilled} onPatch={actions.patch} />
        </div>
      </div>
      {actions.replacing && (
        <ReplaceSheet
          site={site.id}
          item={item}
          file={actions.replacing}
          uses={uses.data}
          locales={locales}
          busy={actions.busy}
          onCancel={actions.cancelReplace}
          onConfirm={actions.replace}
        />
      )}
      {actions.blocked && (
        <DeleteBlocked item={item} uses={actions.blocked} locales={locales} busy={actions.busy} onClose={actions.closeBlocked} onHide={() => actions.setHidden(true)} />
      )}
    </>
  );
}
