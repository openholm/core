import { ArrowLeft } from "lucide-react";
import type { ReactNode, RefObject } from "react";
import { useEffect, useId, useLayoutEffect, useRef } from "react";
import { t } from "../../i18n/t";
import { IconButton } from "../../ui";
import styles from "./phone.module.css";

export interface LayerScreenProps {
  title: string;
  // The save state or the screen's own buttons, on the right.
  status?: ReactNode;
  onBack: () => void;
  // How far the screen is scrolled: it opens there, and keeps it up to date.
  scroll?: RefObject<number>;
  children: ReactNode;
}

// A screen over the document on a phone. It is drawn inside the editor, so its fields are found like any other.
export function LayerScreen({ title, status, onBack, scroll, children }: LayerScreenProps) {
  const titleId = useId();
  const screen = useRef<HTMLDivElement>(null);
  const body = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (scroll && body.current) body.current.scrollTop = scroll.current;
  }, [scroll]);
  useEffect(() => {
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    // The screen itself, not its first field: that would open the keyboard at once.
    if (!screen.current?.contains(opener)) screen.current?.focus({ preventScroll: true });
    const self = screen.current;
    return () => {
      // Something else took the focus on purpose.
      const at = document.activeElement;
      if (at && at !== document.body && !self?.contains(at)) return;
      if (opener?.isConnected && !opener.isContentEditable) opener.focus({ preventScroll: true });
    };
  }, []);
  return (
    <div
      ref={screen}
      role="dialog"
      aria-modal="true"
      aria-labelledby={titleId}
      tabIndex={-1}
      className={styles.layer}
      onKeyDown={(e) => {
        if (e.key !== "Escape" || e.defaultPrevented) return;
        e.preventDefault();
        onBack();
      }}
    >
      <header className={styles.bar}>
        <IconButton label={t("nav.back")} icon={<ArrowLeft size={20} />} onClick={onBack} />
        <h2 id={titleId} className={styles.layerTitle}>
          {title}
        </h2>
        {status}
      </header>
      <div ref={body} className={styles.layerBody} onScroll={scroll && ((e) => void (scroll.current = e.currentTarget.scrollTop))}>
        {children}
      </div>
    </div>
  );
}
