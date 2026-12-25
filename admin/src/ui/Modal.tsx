import { X } from "lucide-react";
import type { KeyboardEvent, ReactNode, RefObject } from "react";
import { useEffect, useId, useRef, useSyncExternalStore } from "react";
import { createPortal } from "react-dom";
import { t } from "../i18n/t";
import { IconButton } from "./Button";
import styles from "./Modal.module.css";
import { useCloseWatcher } from "./useCloseWatcher";
import { usePhone } from "./usePhone";

export interface ModalProps {
  open: boolean;
  title: string;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
  // Element focused on open; defaults to the first control in the body or footer.
  initialFocus?: RefObject<HTMLElement | null>;
  // False: a scrim click and Escape do nothing, only the buttons close (for content that cannot be shown again).
  dismissible?: boolean;
  // "wide": a picker-sized dialog, 920 × 640.
  size?: "default" | "wide";
  // True: the body has no padding, for content that lays out its own panes.
  flush?: boolean;
  // How it looks on a phone: "screen" (the default) fills the screen, "dialog" stays a small centred dialog.
  phone?: "dialog" | "screen";
}

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

// How many dialogs are open: floating panels above every screen (the upload dock) step aside while one is, so they
// never cover a dialog's buttons or sit outside its focus trap.
let openCount = 0;
const openListeners = new Set<() => void>();
function setOpenCount(n: number) {
  openCount = n;
  for (const l of openListeners) l();
}
function subscribeOpen(l: () => void) {
  openListeners.add(l);
  return () => openListeners.delete(l);
}

// True while any Modal is open.
export function useModalOpen(): boolean {
  return useSyncExternalStore(
    subscribeOpen,
    () => openCount > 0,
    () => false,
  );
}

// Dialog in a portal: focus moves in on open, Tab wraps inside, Escape closes (unless not dismissible), focus returns to the opener.
export function Modal({ open, ...rest }: ModalProps) {
  if (!open) return null;
  return createPortal(<ModalContent {...rest} />, document.body);
}

function ModalContent({ title, onClose, children, footer, initialFocus, dismissible = true, size = "default", flush = false, phone: form = "screen" }: Omit<ModalProps, "open">) {
  const titleId = useId();
  const phone = usePhone();
  useCloseWatcher(phone && dismissible, onClose);
  const dialog = useRef<HTMLDivElement>(null);
  const closeButton = useRef<HTMLButtonElement>(null);
  // Held in a ref so the mount effect never re-runs when the parent re-renders.
  const keep = useRef({ initialFocus });
  keep.current = { initialFocus };

  useEffect(() => {
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const node = dialog.current;
    const preferred = keep.current.initialFocus?.current;
    const first = Array.from(node?.querySelectorAll<HTMLElement>(FOCUSABLE) ?? []).find((el) => el !== closeButton.current);
    (preferred ?? first ?? closeButton.current ?? node)?.focus();
    const overflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    setOpenCount(openCount + 1);
    return () => {
      setOpenCount(openCount - 1);
      document.body.style.overflow = overflow;
      if (opener?.isConnected) opener.focus();
    };
  }, []);

  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    if (e.key === "Escape") {
      // Stop here so an outer modal (React tree bubbling through portals) stays open.
      e.stopPropagation();
      e.preventDefault();
      if (dismissible) onClose();
      return;
    }
    if (e.key !== "Tab") return;
    // Items of an open Menu portaled into the dialog are not Tab stops.
    const nodes = Array.from(dialog.current?.querySelectorAll<HTMLElement>(FOCUSABLE) ?? []).filter((el) => !el.closest('[role="menu"]'));
    const firstNode = nodes[0];
    const lastNode = nodes[nodes.length - 1];
    if (!firstNode || !lastNode) {
      e.preventDefault();
      return;
    }
    const active = document.activeElement;
    if (e.shiftKey && (active === firstNode || active === dialog.current)) {
      e.preventDefault();
      lastNode.focus();
    } else if (!e.shiftKey && active === lastNode) {
      e.preventDefault();
      firstNode.focus();
    }
  }

  return (
    <div
      className={styles.scrim}
      data-phone={phone ? form : undefined}
      onMouseDown={(e) => {
        if (dismissible && e.target === e.currentTarget) onClose();
      }}
    >
      <div
        ref={dialog}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        data-phone={phone ? form : undefined}
        className={`${styles.dialog} ${size === "wide" ? styles.wide : ""}`}
        onKeyDown={onKeyDown}
      >
        <header className={styles.header}>
          <h2 id={titleId} className={styles.title}>
            {title}
          </h2>
          <IconButton ref={closeButton} label={t("ui.close")} icon={<X size={16} />} onClick={onClose} />
        </header>
        <div className={`${styles.body} ${flush ? styles.flush : ""}`}>{children}</div>
        {footer && <footer className={styles.footer}>{footer}</footer>}
      </div>
    </div>
  );
}
