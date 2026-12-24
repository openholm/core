import type { DragEvent } from "react";
import { useId, useRef, useState } from "react";
import { t } from "../i18n/t";
import { Button, InlineAlert } from "../ui";
import styles from "./brandfields.module.css";

export interface ImageRules {
  maxBytes: number;
  // MIME types accepted.
  types: string[];
  // Longest side a raster is scaled down to.
  maxSide: number;
}

export interface ImageFileFieldProps {
  label: string;
  hint?: string;
  error?: string;
  required: boolean;
  // {data: "data:<mime>;base64,<...>"}; anything else is not set.
  value: unknown;
  // undefined removes the value.
  onChange: (value: unknown) => void;
  pointer: string;
  readOnly?: boolean;
  image: ImageRules;
}

const KB = 1024;
const typeNames: Record<string, string> = { "image/png": "PNG", "image/webp": "WebP", "image/svg+xml": "SVG" };

type Prepared = { data: string } | { error: string };

// "x-openholm-widget": "image-file": a small image kept in the settings as a data URL. A raster is scaled down in the
// browser, an SVG kept as it is; a file over the limit after that is refused here, before the core would.
export function ImageFileField({ label, hint, error, required, value, onChange, pointer, readOnly, image }: ImageFileFieldProps) {
  const labelId = useId();
  const input = useRef<HTMLInputElement>(null);
  // Reading a file takes a while: the newest callback is the one to call, so an edit made meanwhile is not lost.
  const latest = useRef(onChange);
  latest.current = onChange;
  // Why the last file was refused; the value stays as it was.
  const [refusal, setRefusal] = useState<string | null>(null);
  const [over, setOver] = useState(false);
  const data = isObject(value) && typeof value["data"] === "string" && value["data"] !== "" ? value["data"] : "";
  const limit = Math.round(image.maxBytes / KB);

  async function take(file: File | undefined) {
    if (!file || readOnly) return;
    const made = await prepare(file, image);
    if ("error" in made) {
      setRefusal(made.error);
      return;
    }
    setRefusal(null);
    latest.current({ data: made.data });
  }

  function drop(e: DragEvent) {
    e.preventDefault();
    setOver(false);
    void take(e.dataTransfer.files[0]);
  }

  return (
    <div role="group" aria-labelledby={labelId} className={styles.image}>
      <span id={labelId} className={styles.label}>
        {label}
        {required && <span className={styles.star} aria-hidden="true">{" *"}</span>}
      </span>
      <div
        className={[styles.zone, over ? styles.zoneOver : "", error ? styles.zoneInvalid : ""].filter(Boolean).join(" ")}
        onDragOver={(e) => {
          // Also when read-only: a file dropped anywhere must never make the browser open it.
          e.preventDefault();
          if (!readOnly) setOver(true);
        }}
        onDragLeave={() => setOver(false)}
        onDrop={drop}
      >
        {data ? (
          <div className={styles.previews}>
            <Checker dark={false} src={data} alt={t("forms.image.onLight")} />
            <Checker dark={true} src={data} alt={t("forms.image.onDark")} />
          </div>
        ) : (
          <p className={styles.dropText}>{t("forms.image.drop", { types: typeList(image.types), limit })}</p>
        )}
        <div className={styles.actions}>
          <Button size="sm" disabled={readOnly} data-pointer={pointer} onClick={() => input.current?.click()}>
            {t("forms.image.choose")}
          </Button>
          {data && (
            <Button
              size="sm"
              variant="ghost"
              disabled={readOnly}
              onClick={() => {
                setRefusal(null);
                onChange(undefined);
              }}
            >
              {t("forms.image.remove")}
            </Button>
          )}
          {data && <span className={styles.size}>{t("forms.image.size", { size: kbOf(decodedBytes(data)), limit })}</span>}
        </div>
        <input
          ref={input}
          type="file"
          hidden
          tabIndex={-1}
          accept={image.types.join(",")}
          onChange={(e) => {
            void take(e.target.files?.[0]);
            // The same file chosen again still counts.
            e.target.value = "";
          }}
        />
      </div>
      {refusal && <InlineAlert tone="error">{refusal}</InlineAlert>}
      {error && <p className={styles.error}>{error}</p>}
      {hint && <p className={styles.hint}>{hint}</p>}
    </div>
  );
}

function Checker({ dark, src, alt }: { dark: boolean; src: string; alt: string }) {
  return (
    <span className={[styles.checker, dark ? styles.checkerDark : styles.checkerLight].join(" ")}>
      <img src={src} alt={alt} className={styles.thumb} />
    </span>
  );
}

function isObject(v: unknown): v is Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v);
}

// "PNG, WebP or SVG".
function typeList(types: string[]): string {
  const names = types.map((m) => typeNames[m] ?? m);
  return names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} ${t("forms.image.or")} ${names[names.length - 1]}`;
}

const kbOf = (bytes: number) => Math.max(1, Math.round(bytes / KB));

// Bytes a base64 data URL decodes to.
function decodedBytes(url: string): number {
  const body = url.slice(url.indexOf(",") + 1);
  const pad = body.endsWith("==") ? 2 : body.endsWith("=") ? 1 : 0;
  return Math.floor((body.length * 3) / 4) - pad;
}

function readUrl(file: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result));
    r.onerror = () => reject(r.error);
    r.readAsDataURL(file);
  });
}

function decode(file: Blob): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const url = URL.createObjectURL(file);
    const img = new Image();
    img.onload = () => {
      URL.revokeObjectURL(url);
      resolve(img);
    };
    img.onerror = () => {
      URL.revokeObjectURL(url);
      reject(new Error("decode"));
    };
    img.src = url;
  });
}

// The data URL to store for a chosen file, or why it is refused.
async function prepare(file: File, rules: ImageRules): Promise<Prepared> {
  if (!rules.types.includes(file.type)) return { error: t("forms.image.badType", { types: typeList(rules.types) }) };
  let data: string;
  try {
    data = file.type === "image/svg+xml" ? await readUrl(file) : await raster(file, rules);
  } catch {
    return { error: t("forms.image.unreadable") };
  }
  const bytes = decodedBytes(data);
  if (bytes > rules.maxBytes) return { error: t("forms.image.tooBig", { size: kbOf(bytes), limit: Math.round(rules.maxBytes / KB) }) };
  return { data };
}

// A raster within the side and byte limits is kept as it is; else it is drawn smaller on a canvas and written as WebP
// (PNG where WebP is not accepted: the favicon).
async function raster(file: File, rules: ImageRules): Promise<string> {
  const img = await decode(file);
  const long = Math.max(img.naturalWidth, img.naturalHeight);
  if (long <= rules.maxSide && file.size <= rules.maxBytes) return readUrl(file);
  const scale = Math.min(1, rules.maxSide / long);
  const canvas = document.createElement("canvas");
  canvas.width = Math.max(1, Math.round(img.naturalWidth * scale));
  canvas.height = Math.max(1, Math.round(img.naturalHeight * scale));
  const ctx = canvas.getContext("2d");
  if (!ctx) throw new Error("canvas");
  ctx.drawImage(img, 0, 0, canvas.width, canvas.height);
  const out = canvas.toDataURL(rules.types.includes("image/webp") ? "image/webp" : "image/png", 0.9);
  if (!out.startsWith("data:image/")) throw new Error("canvas");
  return out;
}
