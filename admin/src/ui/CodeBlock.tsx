import { Check, Copy } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { t } from "../i18n/t";
import { IconButton } from "./Button";
import styles from "./CodeBlock.module.css";

// copyText writes to the clipboard; without the async API (non-secure origin) it falls back to execCommand.
export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // fall through to the legacy path
  }
  const area = document.createElement("textarea");
  area.value = text;
  area.setAttribute("readonly", "");
  area.style.position = "fixed";
  area.style.opacity = "0";
  document.body.appendChild(area);
  area.select();
  let ok = false;
  try {
    ok = document.execCommand("copy");
  } catch {
    ok = false;
  }
  area.remove();
  return ok;
}

export interface CodeBlockProps {
  code: string;
}

// A command to run by hand: wraps instead of clipping, with a Copy button.
export function CodeBlock({ code }: CodeBlockProps) {
  const [state, setState] = useState<"idle" | "copied" | "failed">("idle");
  const timer = useRef<number | undefined>(undefined);

  useEffect(() => () => window.clearTimeout(timer.current), []);

  async function copy() {
    const ok = await copyText(code);
    setState(ok ? "copied" : "failed");
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setState("idle"), 2000);
  }

  const label = state === "copied" ? t("ui.code.copied") : t("ui.code.copy");
  return (
    <div className={styles.block}>
      <code className={styles.code}>{code}</code>
      <IconButton
        className={styles.copy}
        label={label}
        icon={state === "copied" ? <Check size={16} /> : <Copy size={16} />}
        onClick={() => void copy()}
      />
      <span className={styles.status} role="status">
        {state === "copied" ? t("ui.code.copied") : state === "failed" ? t("ui.code.copyFailed") : ""}
      </span>
    </div>
  );
}
