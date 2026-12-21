import { Check } from "lucide-react";
import { t } from "../i18n/t";
import type { MenuItem } from "../ui";
import type { Theme } from "./theme";
import { THEMES, useTheme } from "./theme";

// Light / dark / system as account-menu items; the active one carries a check.
export function useThemeMenuItems(): MenuItem[] {
  const [theme, choose] = useTheme();
  return THEMES.map((value: Theme) => ({
    id: `theme-${value}`,
    label: t(`theme.${value}`),
    icon: theme === value ? <Check size={16} aria-hidden="true" /> : <span style={{ width: 16 }} aria-hidden="true" />,
    onSelect: () => choose(value),
  }));
}
