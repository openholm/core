import { useQuery } from "@tanstack/react-query";
import { callJSON } from "../api/client";

// Hand-typed client of the forms module's definition API: module operations are not in the core's
// generated types. Keep it in step with openholm.com/modules/forms/api.go and def.go (formRow, formDetail, Field, Option, ...).

export type FieldType = "text" | "email" | "phone" | "textarea" | "select" | "radio" | "checkbox" | "number" | "date";

export const FIELD_TYPES: FieldType[] = ["text", "email", "phone", "textarea", "select", "radio", "checkbox", "number", "date"];

export const hasOptions = (type: string) => type === "select" || type === "radio" || type === "checkbox";

// Largest and default lengths (def.go): text and phone share one limit, textarea has its own.
export const MAX_FIELDS = 30;
export const MAX_OPTIONS = 30;
export const MAX_NOTIFY = 5;

export interface Option {
  id: string;
  // By language code.
  labels: Record<string, string>;
}

export interface FieldText {
  label: string;
  help?: string;
  placeholder?: string;
}

export interface Field {
  key: string;
  type: FieldType;
  required: boolean;
  maxLength?: number;
  min?: number;
  max?: number;
  step?: number;
  minDate?: string;
  maxDate?: string;
  options?: Option[];
  texts?: Record<string, FieldText>;
  // The key the field was loaded with; absent for a field added now. Never stored.
  prevKey?: string;
}

export interface FormText {
  button?: string;
  success?: string;
}

// A page with the form on it.
export interface PageRef {
  id: string;
  type: string;
  locale: string;
  slug: string;
  title: string;
}

// One row of the Forms table.
export interface FormRow {
  id: number;
  name: string;
  fields: number;
  // The labels in the site's default language, in the form's order.
  fieldLabels: string[];
  messages: number;
  unread: number;
  notifyEmails: string[];
  telegramChatId: string;
  usedOn: PageRef[];
}

export interface FormList {
  forms: FormRow[];
  // The installation can send e-mail / Telegram messages.
  mail: boolean;
  telegram: boolean;
}

// A form for the editor.
export interface FormDetail {
  id: number;
  name: string;
  fields: Field[];
  texts: Record<string, FormText> | null;
  notifyEmails: string[];
  telegramChatId: string;
  // Opaque; sent back with the next save.
  version: string;
  // Field keys that appear in a message: they cannot be changed.
  lockedKeys: string[];
  usedOn: PageRef[];
  mail: boolean;
  telegram: boolean;
  // The site's languages, the default first.
  locales: string[];
}

export type Preset = "contact" | "order" | "blank";

// What a save sends (the request schema: Field.required and Option.id/labels are never left out).
export interface FormBody {
  name: string;
  fields: Field[];
  texts: Record<string, FormText>;
  notifyEmails: string[];
  telegramChatId: string;
  version: string;
}

// "Send a test" per channel: "sent", "skipped: <reason>" or "error: <short error>".
export interface TestResult {
  email: string;
  telegram: string;
}

const base = (site: number) => `/modules/forms/${site}/forms`;

export const formsKey = (site: number) => ["forms-list", site] as const;
export const formKey = (site: number, id: number) => ["forms-get", site, id] as const;

export function useForms(site: number) {
  return useQuery({ queryKey: formsKey(site), queryFn: () => callJSON<FormList>("GET", base(site)) });
}

export interface FormName {
  id: number;
  name: string;
}

export const formNamesKey = (site: number) => ["forms-names", site] as const;

// The names of the forms, for the form block's picker: open to every member of the site, not only to who builds forms.
export function useFormNames(site: number) {
  return useQuery({ queryKey: formNamesKey(site), queryFn: () => callJSON<FormName[]>("GET", `/modules/forms/${site}/names`) });
}

export function useForm(site: number, id: number) {
  return useQuery({ queryKey: formKey(site, id), queryFn: () => callJSON<FormDetail>("GET", `${base(site)}/${id}`), staleTime: Infinity, gcTime: 0 });
}

export const formCalls = (site: number) => ({
  get: (id: number) => callJSON<FormDetail>("GET", `${base(site)}/${id}`),
  create: (body: { name: string; preset: Preset }) => callJSON<FormDetail>("POST", base(site), body),
  update: (id: number, body: FormBody) => callJSON<FormDetail>("PUT", `${base(site)}/${id}`, body),
  remove: (id: number) => callJSON<{ usedOn: PageRef[] }>("DELETE", `${base(site)}/${id}`),
  test: (id: number) => callJSON<TestResult>("POST", `${base(site)}/${id}/test`),
});

// The pages as short addresses: "/hire", with the language when the form is on more than one.
export function pageLabels(pages: PageRef[]): { page: PageRef; label: string }[] {
  const many = new Set(pages.map((p) => p.locale)).size > 1;
  return pages.map((page) => ({ page, label: `/${page.slug.replace(/^\//, "")}${many ? ` · ${page.locale}` : ""}` }));
}
