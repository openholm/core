import { t } from "../i18n/t";
import { Select } from "../ui";
import type { UrlMode } from "../content/address";

// "Language in addresses": whether the default language has a prefix too (/en/about) or only the other ones
// (/uk/about). Shared by the New site form and the Languages screen; the hint shows the chosen mode's addresses.
export function UrlModeSelect({ value, onChange }: { value: UrlMode; onChange: (value: UrlMode) => void }) {
  return (
    <Select
      label={t("urlMode.label")}
      required
      hint={t(value === "prefixed" ? "urlMode.prefixedHint" : "urlMode.unprefixedHint")}
      options={[
        { value: "unprefixed", label: t("urlMode.unprefixed") },
        { value: "prefixed", label: t("urlMode.prefixed") },
      ]}
      value={value}
      onChange={(v) => onChange(v === "prefixed" ? "prefixed" : "unprefixed")}
    />
  );
}
