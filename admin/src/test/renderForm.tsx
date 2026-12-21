import { QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import { useState } from "react";
import { vi } from "vitest";
import { createQueryClient } from "../app/queryClient";
import { SchemaForm } from "../forms/SchemaForm";
import { addMessages } from "../i18n/t";
import type { Schema } from "../forms/SchemaForm";
import type { FieldErrors } from "../forms/validate";
import type { MediaScope } from "../media/scope";
import { MediaScopeContext } from "../media/scope";
import type { ShellValue } from "../shell/context";
import { ShellContext } from "../shell/context";
import { blogManifestOf, meOf, siteA } from "./fixtures";

function Host({ schema, initial, onValue, errors }: { schema: Schema; initial: unknown; onValue: (v: unknown) => void; errors?: FieldErrors }) {
  const [value, setValue] = useState(initial);
  return (
    <SchemaForm
      schema={schema}
      errors={errors}
      value={value}
      onChange={(v) => {
        setValue(v);
        onValue(v);
      }}
    />
  );
}

// A SchemaForm inside the shell of the blog site (blogManifestOf) and the media scope of an entry, as the editor's
// document panel has it. onValue sees every change.
export function renderForm(opts: { schema: Schema; initial?: unknown; manifest?: unknown; scope?: Partial<MediaScope>; errors?: FieldErrors }) {
  const manifest = (opts.manifest ?? blogManifestOf()) as unknown as ShellValue["manifest"];
  // The shell adds the modules' strings when it loads the manifest.
  addMessages(manifest.strings ?? {});
  const shell = { me: meOf(), site: siteA, manifest, setSite: () => {} } as unknown as ShellValue;
  const onValue = vi.fn();
  const view = render(
    <QueryClientProvider client={createQueryClient()}>
      <ShellContext value={shell}>
        <MediaScopeContext value={{ site: 1, locale: "uk", ...opts.scope }}>
          <Host schema={opts.schema} initial={opts.initial ?? {}} onValue={onValue} errors={opts.errors} />
        </MediaScopeContext>
      </ShellContext>
    </QueryClientProvider>,
  );
  return { onValue, ...view };
}
