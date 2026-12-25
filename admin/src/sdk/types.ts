import type { ComponentType, ReactNode } from "react";

// A JSON Schema node of a field, the x-openholm-* keywords included.
export type JSONSchema = Record<string, unknown>;

// What a screen of an extension gets: the rest of the path after its menu item's route ("" or "/42").
export interface ScreenProps {
  path: string;
}

// What a field widget of an extension gets. The form owns the value, dirty state, undo, save and validation; it draws
// the row (label, help, the error at "") around the widget, as for core widgets.
export interface WidgetProps<V = unknown> {
  // undefined: no value yet (the schema default is the widget's business).
  value: V | undefined;
  // The whole new value.
  onChange(next: V): void;
  schema: JSONSchema;
  // For <label htmlFor> and aria.
  id: string;
  // Resolved strings, for widgets that draw their own label.
  label: string;
  help?: string;
  // A locked shared field, the source side of a translation, no edit permission.
  readOnly: boolean;
  // The form's errors at and under this field, keyed by JSON pointer relative to it ("" the field itself,
  // "/2/closes" inside).
  errors: Record<string, string>;
  // The language being edited.
  lang: string;
  // The core's own control for this field (its JSON type's), for a value the widget cannot show; it edits the same
  // value through onChange.
  generic(): ReactNode;
}

export interface ExtensionDef {
  // Screens by name, as MenuItem.Screen names them.
  screens?: Record<string, ComponentType<ScreenProps>>;
  // Widgets by name: "hours" is "x-openholm-widget": "<module>.hours".
  widgets?: Record<string, ComponentType<WidgetProps<any>>>;
}

// An extension as defineExtension returns it: stamped with the SDK line it was built against.
export type Extension = ExtensionDef & { sdk: string };
