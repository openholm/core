import type { Extension, ExtensionDef } from "./types";
import { SDK_LINE } from "./version";

// The default export of a module's admin entry: its screens and widgets, stamped with the SDK line ("0.1") the bundle
// was built against. The admin refuses an entry of another line.
export function defineExtension(def: ExtensionDef): Extension {
  return { ...def, sdk: SDK_LINE };
}
