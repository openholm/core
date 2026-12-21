import { useQueryClient } from "@tanstack/react-query";
import { useId, useState } from "react";
import { ApiError } from "../../api/errors";
import { t } from "../../i18n/t";
import { Button } from "../../ui";
import control from "../../ui/control.module.css";
import type { MediaItem, MediaKind } from "../api";
import { copyFromUrl } from "../api";
import { refreshLists } from "../libraryApi";
import type { MediaScope } from "../scope";
import fieldCss from "../field.module.css";
import pickerCss from "../picker.module.css";
import uploadCss from "../upload.module.css";

// The core's answer to a "From URL" copy, as the field shows it.
function urlError(err: unknown): string {
  if (err instanceof ApiError) {
    switch (err.code) {
      case "url_refused":
        return t("media.url.refused");
      case "url_failed":
        return t("media.url.failed");
      case "too_large":
        return t("media.refused.sizeLimit");
      case "unsupported":
        return t("media.refused.typeList");
      case "too_many_pixels":
        return t("media.refused.pixels");
      case "turn_too_large":
        return t("media.refused.turnPixels");
      case "storage_unavailable":
        return t("media.storageDown");
    }
  }
  return t("media.url.failed");
}

function hostOf(raw: string): string {
  try {
    const u = new URL(raw.trim());
    return u.protocol === "https:" ? u.hostname : "";
  } catch {
    return "";
  }
}

// "From URL": the core copies the file (the browser may not load other sites' images: CSP), credits the host.
interface UrlTabProps {
  formId: string;
  scope: MediaScope;
  gallery: boolean;
  types: MediaKind[];
  onBusy: (busy: boolean) => void;
  onCopied: (it: MediaItem) => void;
}

export function UrlTab({ formId, scope, gallery, types, onBusy, onCopied }: UrlTabProps) {
  const [url, setUrl] = useState("");
  const [busy, setBusyState] = useState(false);
  const setBusy = (b: boolean) => {
    setBusyState(b);
    onBusy(b);
  };
  const [error, setError] = useState<string>();
  const [existing, setExisting] = useState<MediaItem>();
  const client = useQueryClient();
  const host = hostOf(url);
  const inputId = useId();
  const errId = useId();

  async function copy() {
    setBusy(true);
    setError(undefined);
    setExisting(undefined);
    try {
      const it = await copyFromUrl(scope.site, url.trim());
      void refreshLists(client); // a media drawer open beside the picker shows the new file
      if (types.includes(it.kind)) onCopied(it);
      else setError(t("media.refused.typeList"));
    } catch (err) {
      if (err instanceof ApiError && err.status === 409 && err.problem?.existing) setExisting(err.problem.existing);
      else setError(urlError(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      id={formId}
      className={pickerCss.urlForm}
      onSubmit={(e) => {
        e.preventDefault();
        if (url.trim() === "") setError(t("media.url.refused"));
        else if (!busy) void copy();
      }}
    >
      <label className={fieldCss.fieldLabel} htmlFor={inputId}>
        {t("media.picker.urlLabel")}
      </label>
      <input
        id={inputId}
        type="url"
        inputMode="url"
        className={`${control.control} ${fieldCss.mono}`}
        value={url}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? errId : undefined}
        onChange={(e) => setUrl(e.target.value)}
        disabled={!scope.canUpload}
      />
      {error && (
        <p id={errId} className={uploadCss.bad} role="alert">
          {error}
        </p>
      )}
      <p className={fieldCss.help}>{t(gallery ? "media.picker.urlHelp" : "media.picker.urlHelpField")}</p>
      {host && <p className={uploadCss.warn}>{t("media.picker.urlCredit", { host })}</p>}
      {existing && (
        <p className={uploadCss.rowStatus}>
          <span className={uploadCss.warn}>{t("media.upload.duplicate")}</span>{" "}
          <Button size="sm" variant="primary" onClick={() => onCopied(existing)}>
            {t("media.upload.useExisting")}
          </Button>
        </p>
      )}
    </form>
  );
}
