import { LoaderCircle } from "lucide-react";
import type { ComponentProps, MouseEvent, ReactNode } from "react";
import styles from "./Button.module.css";

export type ButtonVariant = "primary" | "secondary" | "ghost" | "danger";
export type ButtonSize = "sm" | "md" | "lg";

export interface ButtonProps extends ComponentProps<"button"> {
  variant?: ButtonVariant;
  size?: ButtonSize;
  // Icon before the label.
  icon?: ReactNode;
  // Blocks clicks and keeps the width; loadingLabel swaps the text for a verb in progress.
  loading?: boolean;
  loadingLabel?: string;
}

function classes(...names: (string | false | undefined)[]) {
  return names.filter(Boolean).join(" ");
}

export function Button({
  variant = "secondary",
  size = "md",
  icon,
  loading = false,
  loadingLabel,
  type = "button",
  className,
  children,
  onClick,
  disabled,
  ...rest
}: ButtonProps) {
  function handleClick(e: MouseEvent<HTMLButtonElement>) {
    if (loading) {
      e.preventDefault();
      return;
    }
    onClick?.(e);
  }

  return (
    <button
      {...rest}
      type={type}
      disabled={disabled}
      aria-busy={loading || undefined}
      aria-disabled={loading || undefined}
      onClick={handleClick}
      className={classes(styles.button, styles[variant], styles[size], loading && styles.loading, className)}
    >
      {loading ? <LoaderCircle className={styles.spinner} size={16} aria-hidden="true" /> : icon}
      <span>{loading && loadingLabel ? loadingLabel : children}</span>
    </button>
  );
}

export interface IconButtonProps extends Omit<ComponentProps<"button">, "aria-label"> {
  // Required: an icon-only button has no other name.
  label: string;
  icon: ReactNode;
  variant?: "ghost" | "secondary";
}

export function IconButton({ label, icon, variant = "ghost", type = "button", className, ...rest }: IconButtonProps) {
  return (
    <button
      {...rest}
      type={type}
      aria-label={label}
      title={label}
      className={classes(styles.button, styles.iconOnly, styles[variant], className)}
    >
      {icon}
    </button>
  );
}
