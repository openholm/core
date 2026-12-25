import { useCallback, useEffect, useRef, useState } from "react";
import { ApiError } from "../api/errors";

export type SaveState = "idle" | "pending" | "saving" | "saved" | "offline" | "failed" | "conflict";

export interface AutosaveOptions {
  // Sends the newest draft. It reads what it needs (draft, version) when it runs, so a queued save
  // carries the version the previous one returned. Throws what the API threw.
  save: () => Promise<void>;
  delayMs?: number;
  // False when there is nothing to send (the draft equals what is saved): the save is skipped, the indicator unchanged.
  hasWork?: () => boolean;
  // False: edits do not schedule a save; only flush() (Ctrl+S, Retry) saves.
  auto?: boolean;
}

export interface Autosave {
  state: SaveState;
  savedAt: Date | null;
  error: unknown;
  // A save is waiting, running or has not succeeded: leaving now would lose edits.
  unsaved: boolean;
  // An edit was made: (re)starts the wait.
  touch: () => void;
  // Saves now; resolves true when nothing is left unsent.
  flush: () => Promise<boolean>;
  // Drops the wait and lets a running request finish; nothing new is sent.
  settle: () => Promise<void>;
  // After a 409 elsewhere (publish): autosave stays off until resume().
  stop: () => void;
  resume: () => void;
}

// A network failure while the browser thinks it is online fires no "online" event: retry after 2 s, 4 s, ... up to 30 s,
// at most 5 times; the Retry button stays.
const RETRY_BASE_MS = 2000;
const RETRY_MAX_MS = 30000;
const RETRY_LIMIT = 5;

const isOnline = () => navigator.onLine !== false;

// fetch rejects with a TypeError when there is no network.
const isNetworkError = (err: unknown) => err instanceof TypeError || !isOnline();

// Saves a draft one request at a time: edits wait `delayMs`, edits made while a request is out are sent after it,
// Ctrl/Cmd+S saves now, a 409 stops everything, no network keeps the edits and retries when the browser is back online.
export function useAutosave({ save, delayMs = 1500, auto = true, hasWork }: AutosaveOptions): Autosave {
  const [state, setStateValue] = useState<SaveState>("idle");
  const [savedAt, setSavedAt] = useState<Date | null>(null);
  const [error, setError] = useState<unknown>(undefined);
  const stateRef = useRef<SaveState>("idle");
  const saveRef = useRef(save);
  saveRef.current = save;
  const hasWorkRef = useRef(hasWork);
  hasWorkRef.current = hasWork;
  const savedAtRef = useRef<Date | null>(null);
  const retryTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const retries = useRef(0);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const loop = useRef<Promise<boolean> | null>(null);
  const queued = useRef(false);
  const stopped = useRef(false);

  const setState = useCallback((next: SaveState) => {
    stateRef.current = next;
    setStateValue(next);
  }, []);

  const clearTimer = useCallback(() => {
    if (timer.current !== null) clearTimeout(timer.current);
    timer.current = null;
  }, []);

  const clearRetry = useCallback(() => {
    if (retryTimer.current !== null) clearTimeout(retryTimer.current);
    retryTimer.current = null;
  }, []);

  const drain = useCallback((): Promise<boolean> => {
    if (stopped.current) return Promise.resolve(false);
    if (loop.current) {
      // The running request is followed by another one.
      queued.current = true;
      return loop.current;
    }
    clearRetry();
    const run = async (): Promise<boolean> => {
      do {
        queued.current = false;
        if (hasWorkRef.current && !hasWorkRef.current()) break;
        if (!isOnline()) {
          setState("offline");
          return false;
        }
        setState("saving");
        try {
          await saveRef.current();
        } catch (err) {
          setError(err);
          if (err instanceof ApiError && err.status === 409 && err.code === "conflict") {
            stopped.current = true;
            setState("conflict");
          } else if (isNetworkError(err)) {
            setState("offline");
            if (isOnline() && retries.current < RETRY_LIMIT) {
              const wait = Math.min(RETRY_BASE_MS * 2 ** retries.current, RETRY_MAX_MS);
              retries.current++;
              retryTimer.current = setTimeout(() => {
                retryTimer.current = null;
                void drain();
              }, wait);
            }
          } else {
            setState("failed");
          }
          return false;
        }
        retries.current = 0;
        savedAtRef.current = new Date();
        setSavedAt(savedAtRef.current);
      } while (queued.current);
      // An edit made while the request was out is already waiting for its own turn.
      setState(timer.current !== null ? "pending" : savedAtRef.current ? "saved" : "idle");
      return true;
    };
    const promise: Promise<boolean> = run().finally(() => {
      if (loop.current === promise) loop.current = null;
    });
    loop.current = promise;
    return promise;
  }, [setState, clearRetry]);

  const touch = useCallback(() => {
    if (!auto || stopped.current) return;
    clearTimer();
    // A new edit goes out with the next attempt, not after the old backoff.
    clearRetry();
    timer.current = setTimeout(() => {
      timer.current = null;
      void drain();
    }, delayMs);
    // Offline stays offline until a save gets through: "Saving…" would promise what cannot happen.
    if (!loop.current && stateRef.current !== "offline") setState("pending");
  }, [auto, delayMs, clearTimer, clearRetry, drain, setState]);

  const flush = useCallback(() => {
    clearTimer();
    // An explicit retry starts the backoff over.
    retries.current = 0;
    return drain();
  }, [clearTimer, drain]);

  const settle = useCallback(async () => {
    clearTimer();
    clearRetry();
    queued.current = false;
    await loop.current;
  }, [clearTimer, clearRetry]);

  const stop = useCallback(() => {
    stopped.current = true;
    clearTimer();
    clearRetry();
    setState("conflict");
  }, [clearTimer, clearRetry, setState]);

  const resume = useCallback(() => {
    stopped.current = false;
    setState("pending");
  }, [setState]);

  useEffect(() => {
    // Ctrl/Cmd+S. The physical key too: on a Ukrainian or Russian layout the letter is not "s".
    function onKey(e: KeyboardEvent) {
      if ((e.metaKey || e.ctrlKey) && (e.code === "KeyS" || e.key.toLowerCase() === "s")) {
        e.preventDefault();
        void flush();
      }
    }
    function onOnline() {
      if (stateRef.current !== "offline") return;
      // Back online: a later network failure gets the whole backoff again.
      retries.current = 0;
      void drain();
    }
    // Another app or a locked phone may be the end of the page: a waiting edit goes out now.
    function onHide() {
      if (document.visibilityState === "hidden" && timer.current !== null) void flush();
    }
    document.addEventListener("keydown", onKey);
    document.addEventListener("visibilitychange", onHide);
    window.addEventListener("online", onOnline);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("visibilitychange", onHide);
      window.removeEventListener("online", onOnline);
      clearTimer();
      clearRetry();
    };
  }, [flush, drain, clearTimer, clearRetry]);

  return {
    state,
    savedAt,
    error,
    unsaved: state === "pending" || state === "saving" || state === "offline" || state === "failed" || state === "conflict",
    touch,
    flush,
    settle,
    stop,
    resume,
  };
}
