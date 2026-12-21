import { useState } from "react";
import { t } from "../../i18n/t";
import { Button } from "../../ui";
import control from "../../ui/control.module.css";
import type { ListParams, MediaItem, MediaKind } from "../api";
import { isPicture, useMediaPages } from "../api";
import { MediaTile } from "../MediaTile";
import type { MediaScope } from "../scope";
import fieldCss from "../field.module.css";
import pickerCss from "../picker.module.css";
import tileCss from "../tile.module.css";

interface GridProps {
  scope: MediaScope;
  params: ListParams;
  types: MediaKind[];
  orderOf: (pid: string) => number;
  // How many files are picked, for "Selected · 2 of 18".
  picked: number;
  inGallery: string[];
  onToggle: (it: MediaItem) => void;
  onAdd: (it: MediaItem) => void;
  withFilters: boolean;
}

// Library and Recent: search, the "Images" and "Unused" chips, the grid, more on demand.
export function LibraryGrid({ scope, params, types, orderOf, picked, inGallery, onToggle, onAdd, withFilters }: GridProps) {
  const [q, setQ] = useState("");
  const pictures = types.filter(isPicture);
  // "Images" starts on where only pictures are taken; a target of every kind (a link to a file) starts with all.
  const [onlyImages, setOnlyImages] = useState(pictures.length > 0 && pictures.length === types.length);
  const [unused, setUnused] = useState(false);
  const kind = onlyImages && pictures.length > 0 ? pictures : types;
  const query: ListParams = { ...params, q: q.trim() || undefined, kind, unused: unused || undefined };
  const list = useMediaPages(scope.site, query);
  const items = list.items;
  return (
    <div className={pickerCss.pickerPane}>
      {withFilters && (
        <div className={pickerCss.pickerTools}>
          <input
            type="search"
            className={`${control.control} ${tileCss.search}`}
            aria-label={t("media.picker.search")}
            placeholder={t("media.picker.search")}
            value={q}
            onChange={(e) => setQ(e.target.value)}
          />
          {pictures.length > 0 && (
            <button type="button" className={`${tileCss.chip} ${onlyImages ? tileCss.chipOn : ""}`} aria-pressed={onlyImages} onClick={() => setOnlyImages((v) => !v)}>
              {t("media.picker.images")}
            </button>
          )}
          <button type="button" className={`${tileCss.chip} ${unused ? tileCss.chipOn : ""}`} aria-pressed={unused} onClick={() => setUnused((v) => !v)}>
            {t("media.picker.unused")}
          </button>
        </div>
      )}
      {list.isPending ? (
        <p className={fieldCss.note}>{t("ui.loading")}</p>
      ) : list.isError ? (
        <p className={fieldCss.note}>{t("shell.loadFailed")}</p>
      ) : items.length === 0 ? (
        <p className={fieldCss.note}>{t("media.picker.none")}</p>
      ) : (
        <div className={pickerCss.pickerGrid}>
          {items.map((it) => (
            <MediaTile
              key={it.pid}
              site={scope.site}
              item={it}
              locale={scope.locale}
              order={orderOf(it.pid)}
              selected={orderOf(it.pid) > 0 ? t("media.tile.selected", { n: picked, total: items.length }) : undefined}
              inGallery={inGallery.includes(it.pid)}
              onToggle={() => onToggle(it)}
              onAdd={() => onAdd(it)}
            />
          ))}
        </div>
      )}
      {list.hasNextPage && (
        <Button size="sm" loading={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()}>
          {t("media.picker.more")}
        </Button>
      )}
    </div>
  );
}
