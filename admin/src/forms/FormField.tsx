import { t } from "../i18n/t";
import { useMediaScope } from "../media/scope";
import { Select, TextField } from "../ui";
import { useFormNames } from "../forms-builder/api";

export interface FormFieldProps {
  label: string;
  hint?: string;
  error?: string;
  required: boolean;
  value: unknown;
  onChange: (value: unknown) => void;
  pointer: string;
}

// "x-openholm-widget": "form" (the form block's `form`): the id of one of the site's forms, chosen by name. An id that
// is no longer among the forms shows as "Form deleted", so the author sees why the block renders nothing.
export function FormField(p: FormFieldProps) {
  const scope = useMediaScope();
  if (scope === null) return <PlainId {...p} />;
  return <FormSelect {...p} site={scope.site} />;
}

// A form shown alone, outside the shell: no site to ask, so the id is edited as the number it is.
function PlainId(p: FormFieldProps) {
  return (
    <TextField
      type="number"
      label={p.label}
      hint={p.hint}
      error={p.error}
      required={p.required}
      data-pointer={p.pointer}
      value={typeof p.value === "number" ? String(p.value) : ""}
      onChange={(e) => p.onChange(e.target.value === "" ? undefined : Number(e.target.value))}
    />
  );
}

function FormSelect({ site, label, hint, error, required, value, onChange, pointer }: FormFieldProps & { site: number }) {
  const list = useFormNames(site);
  const id = typeof value === "number" ? value : undefined;
  const forms = list.data ?? [];
  const options = forms.map((f) => ({ value: String(f.id), label: f.name }));
  const gone = id !== undefined && list.data !== undefined && !forms.some((f) => f.id === id);
  if (gone) options.push({ value: String(id), label: t("formBlock.deleted") });
  // While the forms load, the stored id has an option to stand on, so the select does not flash empty.
  else if (id !== undefined && list.data === undefined) options.push({ value: String(id), label: "…" });
  return (
    <Select
      label={label}
      hint={gone ? t("formBlock.deletedHint") : (hint ?? (list.isError ? t("formBlock.loadFailed") : undefined))}
      error={error}
      required={required}
      placeholder={t("formBlock.none")}
      options={options}
      value={id === undefined ? "" : String(id)}
      onChange={(v) => onChange(v === "" ? undefined : Number(v))}
      data-pointer={pointer}
    />
  );
}
