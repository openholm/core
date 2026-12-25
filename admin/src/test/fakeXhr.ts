import { act } from "@testing-library/react";
import type { MediaItem } from "../media/api";

// XMLHttpRequest as the uploads use it (media/api.ts sendFile): the test answers each request.
export class FakeXHR {
  static all: FakeXHR[] = [];
  status = 0;
  response: unknown = null;
  responseType = "";
  withCredentials = false;
  upload: { onprogress: ((e: { lengthComputable: boolean; loaded: number; total: number }) => void) | null } = { onprogress: null };
  onload: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onabort: (() => void) | null = null;
  open() {}
  setRequestHeader() {}
  send() {
    FakeXHR.all.push(this);
  }
  abort() {
    this.onabort?.();
  }
  async progress(loaded: number, total: number) {
    await act(async () => this.upload.onprogress?.({ lengthComputable: true, loaded, total }));
  }
  async answer(status: number, body: unknown) {
    this.status = status;
    this.response = body;
    await act(async () => this.onload?.());
  }
  async fail() {
    this.status = -1;
    await act(async () => this.onerror?.());
  }
}

export function mediaItem(pid: string, over: Partial<MediaItem> = {}): MediaItem {
  return {
    pid,
    kind: "image",
    mime: "image/jpeg",
    name: `${pid}.jpg`,
    url: `/_media/${pid}/${pid}.jpg`,
    size: 2048,
    width: 1600,
    height: 900,
    pages: 0,
    color: "",
    focal: { x: 0.5, y: 0.5 },
    hidden: false,
    trashed: false,
    text: { en: { alt: `Alt of ${pid}` } },
    uses: 0,
    missingAlt: [],
    folder: 0,
    tags: [],
    createdBy: 0,
    createdByName: "",
    createdAt: "2026-11-18T10:00:00Z",
    updatedAt: "2026-11-18T10:00:00Z",
    version: "a1b2c3d4",
    ...over,
  } as MediaItem;
}

export const photo = (name = "IMG_1.jpg") => new File([new Uint8Array(2048)], name, { type: "image/jpeg" });
