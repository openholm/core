import { CircleAlert, CircleCheck, Info, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import styles from "./InlineAlert.module.css";

export type AlertTone = "info" | "success" | "warning" | "error";

const icons: Record<AlertTone, ReactNode> = {
  info: <Info size={16} />,
  success: <CircleCheck size={16} />,
  warning: <TriangleAlert size={16} />,
  error: <CircleAlert size={16} />,
};

export interface InlineAlertProps {
  tone?: AlertTone;
  children: ReactNode;
  // Optional action, usually a small Button.
  action?: ReactNode;
}

// In the flow, never a layout shift. Warnings and errors are announced at once.
export function InlineAlert({ tone = "info", children, action }: InlineAlertProps) {
  return (
    <div role={tone === "error" || tone === "warning" ? "alert" : "status"} className={`${styles.alert} ${styles[tone]}`}>
      <span className={styles.icon} aria-hidden="true">
        {icons[tone]}
      </span>
      <div className={styles.body}>{children}</div>
      {action}
    </div>
  );
}
