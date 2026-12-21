import { CircleAlert, CircleCheck, Info, LoaderCircle, X } from "lucide-react";
import type { ReactNode } from "react";
import { createContext, useCallback, useContext, useEffect, useRef, useState } from "react";
import { t } from "../i18n/t";
import { Button, IconButton } from "./Button";
import styles from "./Toast.module.css";

export type ToastTone = "success" | "error" | "info" | "loading";

export interface ToastProps {
  message: string;
  tone?: ToastTone;
  // Milliseconds before onDismiss fires; 0 keeps the toast until dismissed. Defaults to 6 s (errors and loading stay).
  timeout?: number;
  onDismiss?: () => void;
  action?: { label: string; onClick: () => void };
  // A second action after the first (Undo · Details).
  action2?: { label: string; onClick: () => void };
}

const DEFAULT_TIMEOUT = 6000;

const icons: Record<ToastTone, ReactNode> = {
  success: <CircleCheck size={16} />,
  error: <CircleAlert size={16} />,
  info: <Info size={16} />,
  loading: <LoaderCircle size={16} className={styles.spin} />,
};

export function Toast({ message, tone = "info", timeout, onDismiss, action, action2 }: ToastProps) {
  const dismiss = useRef(onDismiss);
  dismiss.current = onDismiss;
  const ms = timeout ?? (tone === "error" || tone === "loading" ? 0 : DEFAULT_TIMEOUT);

  useEffect(() => {
    if (ms <= 0) return;
    const id = setTimeout(() => dismiss.current?.(), ms);
    return () => clearTimeout(id);
  }, [ms]);

  return (
    <div role="status" className={`${styles.toast} ${styles[tone]}`}>
      <span className={styles.icon} aria-hidden="true">
        {icons[tone]}
      </span>
      <span className={styles.message}>{message}</span>
      {action && (
        <Button variant="ghost" size="sm" onClick={action.onClick}>
          {action.label}
        </Button>
      )}
      {action2 && (
        <Button variant="ghost" size="sm" onClick={action2.onClick}>
          {action2.label}
        </Button>
      )}
      {onDismiss && <IconButton label={t("ui.dismiss")} icon={<X size={16} />} onClick={onDismiss} />}
    </div>
  );
}

export interface PushOptions extends Omit<ToastProps, "onDismiss"> {}

interface ToastContextValue {
  push: (toast: PushOptions) => number;
  dismiss: (id: number) => void;
}

const ToastContext = createContext<ToastContextValue | null>(null);

const MAX_TOASTS = 3;

// Bottom-left stack, newest last, at most three at once.
export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<{ id: number; props: PushOptions }[]>([]);
  const nextId = useRef(1);

  const dismiss = useCallback((id: number) => setToasts((all) => all.filter((x) => x.id !== id)), []);
  const push = useCallback((props: PushOptions) => {
    const id = nextId.current++;
    setToasts((all) => [...all, { id, props }].slice(-MAX_TOASTS));
    return id;
  }, []);

  return (
    <ToastContext value={{ push, dismiss }}>
      {children}
      <div className={styles.region} role="region" aria-label={t("ui.toast.region")}>
        {toasts.map(({ id, props }) => (
          <Toast key={id} {...props} onDismiss={() => dismiss(id)} />
        ))}
      </div>
    </ToastContext>
  );
}

export function useToast(): ToastContextValue {
  const ctx = useContext(ToastContext);
  if (!ctx) throw new Error("useToast needs a ToastProvider");
  return ctx;
}
