import { Monitor, Smartphone, Tablet } from "lucide-react";
import { t } from "../i18n/t";
import { Segmented } from "../ui";
import styles from "./preview.module.css";

export type Device = "desktop" | "tablet" | "mobile";

// Widths the preview page is laid out at; the frame scales it down to fit.
export const DEVICE_WIDTH: Record<Device, number> = { desktop: 1280, tablet: 768, mobile: 390 };

const ICONS = { desktop: Monitor, tablet: Tablet, mobile: Smartphone };

// Icons only; the names are their labels.
export function DeviceToggle({ value, onChange }: { value: Device; onChange: (d: Device) => void }) {
  return (
    <Segmented
      label={t("preview.device")}
      className={styles.devices}
      value={value}
      onChange={(v) => onChange(v as Device)}
      options={(["desktop", "tablet", "mobile"] as const).map((d) => {
        const Icon = ICONS[d];
        return { value: d, label: t(`preview.device.${d}`), icon: <Icon size={16} aria-hidden="true" /> };
      })}
    />
  );
}
