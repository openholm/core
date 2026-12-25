import type { QueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { formatTime } from "../content/format";
import { t } from "../i18n/t";
import { useToast } from "../ui";
import type { Message } from "./api";
import { inboxCalls, messageKey, NOTE_MAX } from "./api";

// How long typing pauses before the note is saved.
export const NOTE_SAVE_DELAY = 700;

export type NoteStatus = { kind: "idle" } | { kind: "saving" } | { kind: "saved"; time: string } | { kind: "failed" };

export const tooLong = (text: string) => Array.from(text).length > NOTE_MAX;

const statusOf = (m: Message): NoteStatus => (m.noteUpdatedAt ? { kind: "saved", time: formatTime(new Date(m.noteUpdatedAt)) } : { kind: "idle" });

// The private note of one message, saved by itself: a pause in typing, leaving the field, or leaving the message
// saves it. A note over the limit is not sent. Only the server's answer goes into the cached message, so a note is
// never shown as saved when it is not. Until the reader types, a newer note read from the server (a colleague's)
// replaces the one shown.
export function useNote(client: QueryClient, site: number, m: Message) {
  const toast = useToast();
  const [text, setText] = useState(m.note);
  const [status, setStatus] = useState<NoteStatus>(() => statusOf(m));
  const latest = useRef(m.note);
  const saved = useRef(m.note);
  const typed = useRef(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const mounted = useRef(true);
  const busy = useRef(false);
  const id = m.id;
  const sender = m.sender;

  // The message as read again from the server: its note is taken while the reader has not typed here.
  const { note: freshNote, noteUpdatedAt: freshAt } = m;
  useEffect(() => {
    if (typed.current || busy.current) return;
    setText(freshNote);
    latest.current = freshNote;
    saved.current = freshNote;
    setStatus(freshAt ? { kind: "saved", time: formatTime(new Date(freshAt)) } : { kind: "idle" });
  }, [freshNote, freshAt]);

  // One request at a time: while one is in flight, a newer text waits, and the loop sends the newest when it ends. So
  // replies come in order, and only the one that carries the newest text touches the status and the cache.
  const run = useCallback(async () => {
    if (busy.current) return;
    busy.current = true;
    try {
      while (latest.current !== saved.current && !tooLong(latest.current)) {
        const value = latest.current;
        if (mounted.current) setStatus({ kind: "saving" });
        try {
          const answer = await inboxCalls(site).patch(id, { note: value });
          saved.current = value;
          if (latest.current === value) {
            client.setQueryData(messageKey(site, id), answer);
            if (mounted.current) setStatus({ kind: "saved", time: formatTime(answer.noteUpdatedAt ? new Date(answer.noteUpdatedAt) : new Date()) });
          }
        } catch {
          // Not on the server: the next change or leaving tries again. Once the message is closed, a toast says it.
          if (mounted.current) setStatus({ kind: "failed" });
          else toast.push({ message: t("inbox.note.leaveFailed", { sender }), tone: "error" });
          return;
        }
      }
      // Stopped by a text over the limit: nothing is being saved, and the field says why.
      if (latest.current !== saved.current && mounted.current) setStatus({ kind: "idle" });
    } finally {
      busy.current = false;
    }
  }, [client, site, id, sender, toast]);
  const runRef = useRef(run);
  runRef.current = run;

  const flush = useCallback(() => {
    clearTimeout(timer.current);
    void run();
  }, [run]);

  const change = useCallback(
    (value: string) => {
      typed.current = true;
      setText(value);
      latest.current = value;
      clearTimeout(timer.current);
      timer.current = setTimeout(flush, NOTE_SAVE_DELAY);
    },
    [flush],
  );

  // Leaving the message saves what was typed (after a request still in flight); the cache gets the server's answer.
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      clearTimeout(timer.current);
      const value = latest.current;
      if (value === saved.current || tooLong(value)) return;
      void runRef.current();
    };
  }, [client, site, id]);

  // Another app or a locked phone may be the end of the page: what was typed goes out now.
  useEffect(() => {
    const onHide = () => {
      if (document.visibilityState === "hidden") flush();
    };
    document.addEventListener("visibilitychange", onHide);
    return () => document.removeEventListener("visibilitychange", onHide);
  }, [flush]);

  return { text, change, flush, status };
}
