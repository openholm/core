import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { ApiError } from "../api/errors";
import { t } from "../i18n/t";
import { copyText, useToast } from "../ui";
import type { MediaItem, Refusal } from "./api";
import { checkFile, mediaKeys } from "./api";
import type { FilePatch, MediaUse, UnfilledUse } from "./drawerApi";
import { patchFile, rawUrl, replaceFile, trashFile, usesKey } from "./drawerApi";
import { failureText } from "./failure";
import { createFolder, refreshLibrary, restore } from "./libraryApi";
import { useTrackSave } from "./saveTracker";

export interface FileActionsOptions {
  site: number;
  item: MediaItem;
  // The site's public origin; empty while unknown.
  origin: string;
  // Something was saved: the drawer's "Saved 12:02".
  onSaved: () => void;
  // The file left the library (trash): the drawer closes.
  onGone: () => void;
  // The toast's "Where used" after a replace.
  onShowUses: () => void;
}

// What the drawer's buttons do: copy and open the public address, change the file, hide it, trash it with Undo, and
// replace it after the sheet.
export function useFileActions({ site, item, origin, onSaved, onGone, onShowUses }: FileActionsOptions) {
  const client = useQueryClient();
  const toast = useToast();
  const [unfilled, setUnfilled] = useState<UnfilledUse[]>([]);
  const [blocked, setBlocked] = useState<MediaUse[] | null>(null);
  const [replacing, setReplacing] = useState<File | null>(null);
  const [refused, setRefused] = useState<Refusal[]>([]);
  const [busy, setBusy] = useState(false);
  const track = useTrackSave();
  // Changes go out one after another, each with the updatedAt the one before it brought back, so two quick ones
  // never conflict with each other.
  const queue = useRef<Promise<unknown>>(Promise.resolve());
  // The public address on the site's host (/_media/<id>/<name>); the admin's own copy until it is known.
  const publicUrl = origin ? `${origin}${item.url}` : rawUrl(site, item.pid);
  const failed = (err: unknown) => toast.push({ message: failureText(err), tone: "error" });

  function patch(change: FilePatch): Promise<boolean> {
    const run = queue.current.then(() => send(change));
    queue.current = run;
    track(run);
    return run;
  }

  async function send(change: FilePatch): Promise<boolean> {
    try {
      const out = await patchFile(client, site, item, change);
      onSaved();
      // A new default alt reports the uses it could not fill.
      if (Object.values(change.text ?? {}).some((x) => x.alt !== undefined)) setUnfilled(out.unfilled);
      void refreshLibrary(client, site);
      return true;
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        // Someone else changed the file: its newest state is shown, this change is not made.
        toast.push({ message: t("media.file.fileChanged"), tone: "error" });
        void client.invalidateQueries({ queryKey: mediaKeys.item(site, item.pid) });
      } else {
        failed(err);
      }
      return false;
    }
  }

  async function copy() {
    if (await copyText(publicUrl)) toast.push({ message: t("media.file.copied"), tone: "success" });
    else toast.push({ message: t("media.file.copyFailed"), tone: "error" });
  }

  const openTab = () => window.open(publicUrl, "_blank", "noopener");

  async function setHidden(hidden: boolean) {
    setBusy(true);
    const ok = await patch({ hidden });
    setBusy(false);
    if (!ok) return;
    setBlocked(null);
    toast.push({ message: t(hidden ? "media.file.hidden" : "media.file.shown"), tone: "success" });
  }

  async function newFolder(name: string) {
    try {
      const f = await createFolder(site, name);
      await patch({ folder: f.id });
    } catch {
      toast.push({ message: t("media.lib.groupFailed"), tone: "error" });
    }
  }

  // Delete…: an unused file goes to the trash with Undo; a used one shows where it is used (409 in_use).
  async function remove() {
    try {
      await trashFile(site, item.pid);
    } catch (err) {
      if (err instanceof ApiError && err.code === "in_use") setBlocked(err.problem?.uses ?? []);
      else failed(err);
      return;
    }
    onGone();
    void refreshLibrary(client, site);
    const id = toast.push({
      message: t("media.lib.bulk.trashedOne", { name: item.name }),
      tone: "success",
      // Undo holds longer than other toasts.
      timeout: 8000,
      action: {
        label: t("media.lib.bulk.undo"),
        onClick: () => {
          toast.dismiss(id);
          void restore(site, [item.pid])
            .then(() => refreshLibrary(client, site))
            .catch(failed);
        },
      },
    });
  }

  // A picked file: refused at once when it cannot replace this one, else the sheet.
  function pick(file: File) {
    const r = checkFile(file, [item.kind]);
    setRefused(r ? [r] : []);
    if (!r) setReplacing(file);
  }

  async function replace() {
    if (!replacing) return;
    setBusy(true);
    try {
      const out = await replaceFile(site, item.pid, replacing);
      client.setQueryData(mediaKeys.item(site, item.pid), out);
      const uses = client.getQueryData<MediaUse[]>(usesKey(site, item.pid)) ?? [];
      const docs = new Set(uses.filter((u) => u.owner === "entry" && !u.restricted).map((u) => `${u.type}:${u.doc || u.entry}`)).size;
      setReplacing(null);
      onSaved();
      void refreshLibrary(client, site);
      // No Undo: it went out.
      toast.push(
        docs === 0
          ? { message: t("media.file.replacedNone", { name: item.name }), tone: "success" }
          : {
              message: t(docs === 1 ? "media.file.replacedOne" : "media.file.replaced", { n: docs }),
              tone: "success",
              action: { label: t("media.file.whereUsed"), onClick: onShowUses },
            },
      );
    } catch (err) {
      setReplacing(null);
      if (err instanceof ApiError && err.code === "kind_mismatch") setRefused([{ name: replacing.name, types: [item.kind] }]);
      else failed(err);
    } finally {
      setBusy(false);
    }
  }

  return {
    publicUrl,
    busy,
    unfilled,
    blocked,
    replacing,
    refused,
    patch,
    copy: () => void copy(),
    openTab,
    setHidden: (hidden: boolean) => void setHidden(hidden),
    newFolder: (name: string) => void newFolder(name),
    remove: () => void remove(),
    pick,
    replace: () => void replace(),
    cancelReplace: () => setReplacing(null),
    closeBlocked: () => setBlocked(null),
    clearRefused: () => setRefused([]),
  };
}
