import type { MediaItem } from "./api";
import { sendPoster } from "./api";

// The frame a poster is taken from when nobody chose one: one second in, or the middle of a shorter video.
export function posterTime(duration: number): number {
  return Number.isFinite(duration) && duration > 0 ? Math.min(1, duration / 2) : 0;
}

// A video that has not given a frame by then never will (an unsupported codec, a stalled read).
export const POSTER_TIMEOUT_MS = 10_000;

// Draws the frame of the video at src (a local blob: URL or the admin's raw URL, both same-origin, so the canvas
// stays readable) at `at` seconds, or at posterTime when undefined, into a PNG (no ffmpeg on the server).
export function capturePoster(src: string, at?: number): Promise<Blob> {
  return new Promise((resolve, reject) => {
    const video = document.createElement("video");
    video.muted = true;
    video.preload = "auto";
    video.playsInline = true;
    let timer = 0;
    const done = () => {
      window.clearTimeout(timer);
      video.onloadedmetadata = video.onseeked = video.onerror = null;
      video.removeAttribute("src");
    };
    const fail = (why: string) => {
      done();
      reject(new Error(`poster: ${why}`));
    };
    timer = window.setTimeout(() => fail("timed out"), POSTER_TIMEOUT_MS);
    video.onerror = () => fail("the video could not be read");
    video.onloadedmetadata = () => {
      const target = at ?? posterTime(video.duration);
      // Never past the last frame.
      video.currentTime = Math.max(0, Math.min(target, (video.duration || target) - 0.05));
    };
    video.onseeked = () => {
      const canvas = document.createElement("canvas");
      canvas.width = video.videoWidth;
      canvas.height = video.videoHeight;
      const ctx = canvas.getContext("2d");
      if (!ctx || canvas.width === 0 || canvas.height === 0) {
        fail("no frame");
        return;
      }
      ctx.drawImage(video, 0, 0, canvas.width, canvas.height);
      canvas.toBlob((blob) => {
        done();
        if (blob) resolve(blob);
        else reject(new Error("poster: the frame could not be encoded"));
      }, "image/png");
    };
    video.src = src;
  });
}

// Captures a frame of src and sets it as the poster of the site's video pid. The caller owns src (a blob: URL it
// revokes once this settles, which it always does: capturePoster times out).
export async function setPoster(site: number, pid: string, src: string, at?: number): Promise<MediaItem> {
  return sendPoster(site, pid, await capturePoster(src, at));
}
