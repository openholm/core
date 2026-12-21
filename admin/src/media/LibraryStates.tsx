import { CircleAlert, ImageUp, LoaderCircle, RotateCw, SearchX, Upload } from "lucide-react";
import { useEffect, useState } from "react";
import { ApiError } from "../api/errors";
import { t } from "../i18n/t";
import { Button, Skeleton } from "../ui";
import type { MediaKind } from "./api";
import styles from "./library.module.css";

// After this long a loading library says that it is slow.
export const SLOW_AFTER = 3000;

// Loading and slow: skeleton tiles; it is shown only while loading, so the wait counts from its mount.
export function LoadingFiles() {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const id = setTimeout(() => setSlow(true), SLOW_AFTER);
    return () => clearTimeout(id);
  }, []);
  return (
    <>
      <div className={styles.skeletons} role="status" aria-busy="true" aria-label={t("media.lib.loading")}>
        {Array.from({ length: 12 }, (_, i) => (
          <div key={i} className={styles.skeletonCard}>
            <Skeleton height={132} />
            <div className={styles.skeletonText}>
              <Skeleton height={12} width="80%" />
              <Skeleton height={10} width="55%" />
            </div>
          </div>
        ))}
      </div>
      {slow && (
        <p className={styles.slow}>
          <LoaderCircle size={14} className={styles.spin} aria-hidden="true" />
          {t("media.lib.slow")}
        </p>
      )}
    </>
  );
}

// Empty: nothing uploaded yet.
export function NoFiles({ site, onUpload }: { site: string; onUpload?: () => void }) {
  return (
    <div className={`${styles.state} ${styles.stateEmpty}`}>
      <span className={styles.stateIcon} aria-hidden="true">
        <ImageUp size={22} />
      </span>
      <h2>{t("media.lib.empty.title", { site })}</h2>
      {onUpload && (
        <>
          <p>{t("media.lib.empty.body")}</p>
          <div className={styles.stateActions}>
            <Button variant="primary" icon={<Upload size={16} />} onClick={onUpload}>
              {t("media.lib.empty.upload")}
            </Button>
          </div>
        </>
      )}
      <p className={styles.types}>{t("media.lib.types")}</p>
    </div>
  );
}

export interface NoMatchProps {
  q: string;
  kinds: MediaKind[];
  onClear: () => void;
  onAllTypes: () => void;
}

// No results: what was searched, among which types.
export function NoMatch({ q, kinds, onClear, onAllTypes }: NoMatchProps) {
  const among = kinds.map((k) => t(`media.lib.among.${k}`)).join(", ");
  const title = q && among ? t("media.lib.none.qTypes", { q, types: among }) : q ? t("media.lib.none.q", { q }) : t("media.lib.none.filters");
  return (
    <div className={styles.state}>
      <span className={styles.stateIcon} aria-hidden="true">
        <SearchX size={22} />
      </span>
      <h2>{title}</h2>
      {q && <p>{t(among ? "media.lib.none.bodyTypes" : "media.lib.none.body")}</p>}
      <div className={styles.stateActions}>
        <Button onClick={onClear}>{t("media.lib.none.clear")}</Button>
        {among && (
          <Button variant="ghost" onClick={onAllTypes}>
            {t("media.lib.none.allTypes")}
          </Button>
        )}
      </div>
    </div>
  );
}

// Error: the list did not load; Details names the answer.
export function LoadFailed({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  const [details, setDetails] = useState(false);
  const what = error instanceof ApiError ? `HTTP ${error.status}${error.code ? ` · ${error.code}` : ""}` : String(error);
  return (
    <div className={styles.state}>
      <span className={`${styles.stateIcon} ${styles.stateIconError}`} aria-hidden="true">
        <CircleAlert size={22} />
      </span>
      <h2>{t("media.lib.error.title")}</h2>
      <p>{t("media.lib.error.body")}</p>
      <div className={styles.stateActions}>
        <Button variant="primary" icon={<RotateCw size={16} />} onClick={onRetry}>
          {t("media.lib.error.retry")}
        </Button>
        <Button variant="ghost" aria-expanded={details} onClick={() => setDetails((d) => !d)}>
          {t("media.lib.error.details")}
        </Button>
      </div>
      {details && <code className={styles.details}>{what}</code>}
    </div>
  );
}
