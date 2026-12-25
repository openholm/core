import { useContext, useId, useLayoutEffect, useState } from "react";
import type { ReactNode } from "react";
import { t } from "../i18n/t";
import { MediaScopeContext } from "../media/scope";
import { ShellContext } from "../shell/context";
import type { WidgetProps } from "../sdk/types";
import { InlineAlert, Skeleton } from "../ui";
import type { Schema } from "../forms/resolve";
import type { FieldErrors } from "../forms/validate";
import { Boundary } from "./Boundary";
import type { ExtensionFiles } from "./loader";
import { useExtension } from "./loader";

export interface ExtensionFieldProps {
  // "<module>.<name>", the schema's x-openholm-widget.
  widget: string;
  schema: Schema;
  value: unknown;
  onChange: (value: unknown) => void;
  pointer: string;
  errors: FieldErrors;
  readOnly: boolean;
  label: string;
  hint?: string;
  error?: string;
  required: boolean;
  // The row around the widget: label, hint and the error at the field itself, as for core widgets; bare: without them,
  // while the widget shows the core's control, which brings its own.
  frame: (control: ReactNode, bare?: boolean) => ReactNode;
  // The core control of the same schema without the module widget, for when the widget is not there.
  generic: () => ReactNode;
}

// The errors at and under pointer, keyed relative to it ("" the field itself, "/2/closes" inside).
export function errorsUnder(errors: FieldErrors, pointer: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(errors)) {
    if (k === pointer) out[""] = v;
    else if (k.startsWith(`${pointer}/`)) out[k.slice(pointer.length)] = v;
  }
  return out;
}

// A field whose widget a module's admin extension draws. Until the module loads it shows a skeleton of the field. A
// module off for the site, a bundle without the widget, a failing import or a widget that throws leave the field to
// the generic control of its JSON type, with a warning: the value stays as it is.
export function ExtensionField(p: ExtensionFieldProps) {
  const shell = useContext(ShellContext);
  const module = p.widget.slice(0, p.widget.indexOf("."));
  const files = shell?.manifest.extensions?.[module];
  const fallback = () => <Unavailable widget={p.widget} generic={p.generic} />;
  if (!files) return fallback();
  return (
    <Boundary key={p.widget} fallback={fallback}>
      <Widget {...p} module={module} files={files} />
    </Boundary>
  );
}

function Widget(p: ExtensionFieldProps & { module: string; files: ExtensionFiles }) {
  const id = useId();
  const scope = useContext(MediaScopeContext);
  const shell = useContext(ShellContext);
  const { def, error } = useExtension(p.module, p.files);
  // How many of the core's own controls the widget shows now (generic).
  const [generics, setGenerics] = useState(0);
  if (error) throw error;
  if (!def) return p.frame(<span role="status" aria-label={t("ui.loading")}><Skeleton height={36} /></span>);
  const name = p.widget.slice(p.module.length + 1);
  const Drawn = def.widgets?.[name];
  if (!Drawn) throw new Error(`module "${p.module}": the admin extension has no widget "${name}"`);
  const props: WidgetProps = {
    value: p.value,
    onChange: p.onChange,
    schema: p.schema,
    id,
    label: p.label,
    help: p.hint,
    readOnly: p.readOnly,
    errors: errorsUnder(p.errors, p.pointer),
    lang: scope?.locale ?? shell?.lang ?? shell?.manifest.site.defaultLocale ?? "",
    generic: () => <Generic count={setGenerics}>{p.generic()}</Generic>,
  };
  return p.frame(<Drawn {...props} />, generics > 0);
}

// The core's control inside a widget: it counts itself while shown, before the browser paints.
function Generic({ count, children }: { count: (step: (n: number) => number) => void; children: ReactNode }) {
  useLayoutEffect(() => {
    count((n) => n + 1);
    return () => count((n) => n - 1);
  }, [count]);
  return children;
}

function Unavailable({ widget, generic }: { widget: string; generic: () => ReactNode }) {
  return (
    <div>
      <InlineAlert tone="warning">{t("ext.widgetMissing", { widget })}</InlineAlert>
      {generic()}
    </div>
  );
}
