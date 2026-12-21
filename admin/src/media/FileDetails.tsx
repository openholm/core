import { X } from "lucide-react";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import type { MediaItem } from "./api";
import { formatDims, formatSize } from "./api";
import { formatDuration, typeLabel } from "./drawerFormat";
import { GroupMenu } from "./GroupMenu";
import { useGroups } from "./libraryApi";
import { Popover } from "./Popover";
import type { VideoMeta } from "./VideoPreview";
import styles from "./drawer.module.css";

export interface FileDetailsProps {
  site: number;
  item: MediaItem;
  // "https://site.test": where the site serves the file; empty while unknown.
  origin: string;
  // What the player read of a video.
  video?: VideoMeta;
  canManage: boolean;
  // A new folder (its id, 0 for none) or new tags.
  onFolder: (id: number) => void;
  onNewFolder: (name: string) => void;
  onTags: (tags: string[]) => void;
}

// The size row of a kind: "Size" pixels, a PDF's "Pages", a video's "Size · length", a vector's any size.
function sizeRow(item: MediaItem, video?: VideoMeta): [string, string] {
  switch (item.kind) {
    case "pdf":
      return [t("media.file.pages"), item.pages > 0 ? String(item.pages) : t("media.lib.dash")];
    case "svg":
      return [t("media.file.size"), t("media.file.anySize")];
    case "video": {
      const dims = video && video.width > 0 ? `${video.width} × ${video.height}` : formatDims(item);
      const length = video ? formatDuration(video.duration) : "";
      return [t("media.file.sizeLength"), [dims, length].filter(Boolean).join(" · ") || t("media.lib.dash")];
    }
    default:
      return [t("media.file.size"), formatDims(item) || t("media.lib.dash")];
  }
}

// The file's facts, with its folder and tags (created inline from the drawer).
export function FileDetails({ site, item, origin, video, canManage, onFolder, onNewFolder, onTags }: FileDetailsProps) {
  const folders = useGroups(site, "folders");
  const folder = folders.data?.find((f) => f.id === item.folder)?.name ?? "";
  const [sizeLabel, sizeValue] = sizeRow(item, video);
  const uploaded = [formatDateTime(item.createdAt), item.createdByName].filter(Boolean).join(" · ");
  const host = origin.replace(/^https?:\/\//, "");

  return (
    <dl className={styles.dl}>
      <dt>{t("media.file.typeLabel")}</dt>
      <dd>{typeLabel(item)}</dd>
      <dt>{sizeLabel}</dt>
      <dd>{sizeValue}</dd>
      <dt>{t("media.file.fileSize")}</dt>
      <dd>{formatSize(item.size)}</dd>
      <dt>{t("media.file.uploaded")}</dt>
      <dd>{uploaded}</dd>
      <dt>{t("media.file.address")}</dt>
      <dd className={styles.address} title={`${host}${item.url}`}>
        {`${host}${item.url}`}
      </dd>
      <dt>{t("media.lib.folder")}</dt>
      <dd>
        {canManage ? (
          <Popover label={t("media.lib.bulk.move")} triggerClass={`${styles.linkButton}`} trigger={folder || t("media.lib.noFolder")}>
            {(close) => (
              <GroupMenu
                site={site}
                kind="folders"
                active={item.folder > 0 ? String(item.folder) : "none"}
                extra={[{ value: "none", label: t("media.lib.noFolder") }]}
                onPick={(value) => {
                  close();
                  onFolder(value === "none" ? 0 : Number(value));
                }}
                onCreate={(name) => {
                  close();
                  onNewFolder(name);
                }}
              />
            )}
          </Popover>
        ) : (
          folder || t("media.lib.noFolder")
        )}
      </dd>
      <dt>{t("media.file.tags")}</dt>
      <dd className={styles.tags}>
        {item.tags.length === 0 && !canManage && t("media.lib.dash")}
        {item.tags.map((tag) => (
          <span key={tag} className={styles.tag}>
            {tag}
            {canManage && (
              <button type="button" className={styles.tagRemove} aria-label={t("media.file.removeTag", { name: tag })} onClick={() => onTags(item.tags.filter((x) => x !== tag))}>
                <X size={12} aria-hidden="true" />
              </button>
            )}
          </span>
        ))}
        {canManage && (
          <Popover label={t("media.lib.bulk.addTag")} triggerClass={`${styles.linkButton}`} trigger={t("media.lib.bulk.addTag")}>
            {(close) => (
              <GroupMenu
                site={site}
                kind="tags"
                onPick={(_, g) => {
                  close();
                  if (g && !item.tags.includes(g.name)) onTags([...item.tags, g.name]);
                }}
                onCreate={(name) => {
                  close();
                  if (!item.tags.includes(name)) onTags([...item.tags, name]);
                }}
              />
            )}
          </Popover>
        )}
      </dd>
    </dl>
  );
}
