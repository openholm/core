import { useCallback, useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import { t } from "../i18n/t";
import { Button } from "./Button";
import { Modal } from "./Modal";

export interface ConfirmOptions {
  title: string;
  message: ReactNode;
  // A verb ("Move to trash"), never "OK".
  confirmLabel: string;
  cancelLabel?: string;
  destructive?: boolean;
  // Focus starts on Cancel without a danger button: for a step visible outside, which Enter must not confirm.
  safeFocus?: boolean;
}

export interface ConfirmDialogProps extends ConfirmOptions {
  open: boolean;
  onResolve: (confirmed: boolean) => void;
}

// A destructive or safeFocus confirm starts on Cancel so Enter never destroys or publishes by accident.
export function ConfirmDialog({ open, title, message, confirmLabel, cancelLabel, destructive, safeFocus, onResolve }: ConfirmDialogProps) {
  const cancel = useRef<HTMLButtonElement>(null);
  const confirm = useRef<HTMLButtonElement>(null);
  return (
    <Modal
      open={open}
      title={title}
      phone="dialog"
      onClose={() => onResolve(false)}
      initialFocus={destructive || safeFocus ? cancel : confirm}
      footer={
        <>
          <Button ref={cancel} onClick={() => onResolve(false)}>
            {cancelLabel ?? t("ui.cancel")}
          </Button>
          <Button ref={confirm} variant={destructive ? "danger" : "primary"} onClick={() => onResolve(true)}>
            {confirmLabel}
          </Button>
        </>
      }
    >
      {message}
    </Modal>
  );
}

// Promise style: `if (await confirm({...})) ...`; render `dialog` once in the component.
export function useConfirm() {
  const [options, setOptions] = useState<ConfirmOptions | null>(null);
  const resolver = useRef<((confirmed: boolean) => void) | null>(null);

  const confirm = useCallback((next: ConfirmOptions) => {
    return new Promise<boolean>((resolve) => {
      // A newer question supersedes a pending one: it settles as "no".
      resolver.current?.(false);
      resolver.current = resolve;
      setOptions(next);
    });
  }, []);

  const settle = useCallback((confirmed: boolean) => {
    resolver.current?.(confirmed);
    resolver.current = null;
    setOptions(null);
  }, []);

  // A host that unmounts mid-question must not leave its caller waiting forever.
  useEffect(
    () => () => {
      resolver.current?.(false);
      resolver.current = null;
    },
    [],
  );

  const dialog = options ? <ConfirmDialog open {...options} onResolve={settle} /> : null;
  return { confirm, dialog };
}
