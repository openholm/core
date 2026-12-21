import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { t } from "../i18n/t";
import { Button, Skeleton, useToast } from "../ui";
import type { MediaItem } from "./api";
import { mediaKeys, sendPoster, thumbUrl } from "./api";
import { rawUrl } from "./drawerApi";
import { formatDuration } from "./drawerFormat";
import { failureText } from "./failure";
import { refreshLibrary } from "./libraryApi";
import { capturePoster } from "./poster";
import styles from "./drawer.module.css";

// How many frames the poster chooser offers (a strip of five).
const FRAMES = 5;

interface Frame {
  at: number;
  blob: Blob;
  url: string;
}

export interface VideoMeta {
  width: number;
  height: number;
  duration: number;
}

export interface VideoPreviewProps {
  site: number;
  item: MediaItem;
  // media.manage or the uploader: the poster may be set (the poster route's rule).
  canPoster: boolean;
  // The player read the video's size and length (the core does not store them).
  onMeta: (meta: VideoMeta) => void;
  onSaved: () => void;
}

// A video's player and its poster frame: on request, frames across the video, captured in the browser from the
// admin's own copy (no ffmpeg on the server); a click sends that frame as the poster.
export function VideoPreview({ site, item, canPoster, onMeta, onSaved }: VideoPreviewProps) {
  const client = useQueryClient();
  const toast = useToast();
  const src = rawUrl(site, item.pid, item.version);
  const [duration, setDuration] = useState(0);
  const [frames, setFrames] = useState<Frame[]>([]);
  const [chosen, setChosen] = useState<number | null>(null);
  const [busy, setBusy] = useState(false);
  // Capturing ended: every frame is in, or the browser could not draw one.
  const [done, setDone] = useState(false);
  // Frames are read only when asked for: each one reads the video again.
  const [asked, setAsked] = useState(false);
  // The button that asked goes away: focus moves to the strip, not out of the drawer.
  const strip = useRef<HTMLUListElement>(null);
  useEffect(() => {
    if (asked) strip.current?.focus();
  }, [asked]);

  // The frames, one after another (one video read at a time); dropped with the file.
  useEffect(() => {
    if (!asked || !canPoster || duration <= 0) return;
    let live = true;
    const made: Frame[] = [];
    void (async () => {
      for (let i = 0; i < FRAMES && live; i++) {
        const at = ((i + 0.5) * duration) / FRAMES;
        try {
          const blob = await capturePoster(src, at);
          if (!live) return;
          const frame = { at, blob, url: URL.createObjectURL(blob) };
          made.push(frame);
          setFrames((f) => [...f, frame]);
        } catch {
          break; // a video the browser cannot draw: no more frames to offer
        }
      }
      if (live) setDone(true);
    })();
    return () => {
      live = false;
      for (const f of made) URL.revokeObjectURL(f.url);
      setFrames([]);
      setDone(false);
    };
  }, [src, duration, canPoster, asked]);

  async function choose(f: Frame) {
    if (busy) return;
    setBusy(true);
    try {
      const out = await sendPoster(site, item.pid, f.blob);
      client.setQueryData(mediaKeys.item(site, item.pid), out);
      setChosen(f.at);
      onSaved();
      void refreshLibrary(client, site);
    } catch (err) {
      toast.push({ message: failureText(err), tone: "error" });
    } finally {
      setBusy(false);
    }
  }

  return (
    <>
      <div className={`${styles.preview} ${styles.dark}`}>
        <video
          className={styles.video}
          src={src}
          controls
          preload="metadata"
          poster={item.poster ? thumbUrl(site, item.poster, item.posterVersion) : undefined}
          onLoadedMetadata={(e) => {
            const v = e.currentTarget;
            setDuration(v.duration);
            onMeta({ width: v.videoWidth, height: v.videoHeight, duration: v.duration });
          }}
        />
      </div>
      <div className={styles.block}>
        <div className={styles.secHead}>
          <span className={styles.secTitle}>{t("media.file.poster")}</span>
          {chosen !== null && <span className={styles.secAside}>{formatDuration(chosen)}</span>}
        </div>
        {canPoster && duration > 0 && !asked && (
          <Button size="sm" variant="secondary" onClick={() => setAsked(true)}>
            {t("media.file.chooseFrame")}
          </Button>
        )}
        {asked && canPoster && duration > 0 && !(done && frames.length === 0) && (
          <ul ref={strip} tabIndex={-1} className={styles.frames} aria-label={t("media.file.frames")} aria-busy={!done || busy || undefined}>
            {Array.from({ length: done ? frames.length : FRAMES }, (_, i) => {
              const f = frames[i];
              return (
                <li key={i}>
                  {f ? (
                    <button
                      type="button"
                      className={styles.frame}
                      aria-pressed={chosen === f.at}
                      aria-label={t("media.file.frame", { time: formatDuration(f.at) })}
                      disabled={busy}
                      onClick={() => void choose(f)}
                    >
                      <img src={f.url} alt="" />
                    </button>
                  ) : (
                    <Skeleton shape="block" height="100%" />
                  )}
                </li>
              );
            })}
          </ul>
        )}
        <p className={styles.help}>{t("media.file.posterHelp")}</p>
      </div>
    </>
  );
}
