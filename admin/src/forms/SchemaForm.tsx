import type { ReactNode } from "react";
import { Node } from "./fields";
import styles from "./forms.module.css";
import type { Schema } from "./resolve";
import { resolveSchema } from "./resolve";
import type { FieldErrors } from "./validate";

export type { Schema } from "./resolve";
export type { FieldErrors } from "./validate";

export interface SchemaFormProps {
  schema: Schema;
  value: unknown;
  onChange: (value: unknown) => void;
  // Keyed by full JSON pointer, i.e. `pointer` + the field path ("/fields" + "/title").
  errors?: FieldErrors;
  // Where `value` lives in the document the errors refer to; "" when it is the whole document.
  pointer?: string;
  readOnly?: boolean;
  // The site's languages, default first, for fields marked "x-openholm-locales".
  locales?: string[];
  // Hidden languages: no row, their stored value is kept as it is.
  hiddenLocales?: string[];
  // A translation's form: its top-level "x-openholm-shared" fields are shown disabled, edited in locale (at href).
  shared?: { locale: string; href?: string };
  // Drawn under a field of the form itself (a block's texts for single themes).
  under?: (name: string) => ReactNode;
}

const NO_ERRORS: FieldErrors = {};

// Renders the subset of JSON Schema the modules use; anything else becomes a read-only JSON box.
export function SchemaForm({ schema, value, onChange, errors = NO_ERRORS, pointer = "", readOnly = false, locales, hiddenLocales, shared, under }: SchemaFormProps) {
  const root = resolveSchema(schema, schema) ?? {};
  return (
    // A disabled fieldset also disables every button and input inside it.
    <fieldset className={styles.form} disabled={readOnly}>
      <Node
        ctx={{ root: schema, errors, readOnly, locales, hiddenLocales, shared, under }}
        schema={root}
        name=""
        value={value}
        onChange={onChange}
        pointer={pointer}
        required
        depth={0}
        bare
      />
    </fieldset>
  );
}
