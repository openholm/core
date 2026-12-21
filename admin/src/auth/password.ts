import { t } from "../i18n/t";

export const MIN_PASSWORD_CHARS = 12;
const MAX_PASSWORD_BYTES = 1024;

// The same rule the server enforces; checking here saves a round trip. Returns a message or null.
export function passwordProblem(password: string): string | null {
  if (Array.from(password).length < MIN_PASSWORD_CHARS) return t("password.short", { min: MIN_PASSWORD_CHARS });
  if (new TextEncoder().encode(password).length > MAX_PASSWORD_BYTES) return t("password.long");
  return null;
}
