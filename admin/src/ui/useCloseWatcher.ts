import { useEffect, useRef, useState } from "react";

interface Watcher {
  onclose: (() => void) | null;
  destroy: () => void;
}

// Closes a sheet or a dialog on the system Back (Android) where the browser has CloseWatcher; elsewhere does nothing.
export function useCloseWatcher(open: boolean, onClose: () => void): void {
  const close = useRef(onClose);
  close.current = onClose;
  // A watcher serves one close: when the owner stays open after it, the next one takes over.
  const [round, setRound] = useState(0);
  useEffect(() => {
    const Ctor = (window as { CloseWatcher?: new () => Watcher }).CloseWatcher;
    if (!open || !Ctor) return;
    const watcher = new Ctor();
    watcher.onclose = () => {
      close.current();
      setRound((n) => n + 1);
    };
    return () => {
      watcher.onclose = null;
      watcher.destroy();
    };
  }, [open, round]);
}
