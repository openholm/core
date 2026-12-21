import { viaToken } from "../history/api";
import { t } from "../i18n/t";
import { formatDateTime } from "./format";
import type { Entry } from "./useEntry";

type Author = Pick<Entry, "updatedBy" | "updatedByName" | "updatedByTokenName">;

// "by you" for the signed-in user, "by <name>" for someone else, "" when nobody is recorded or the account has
// no name (the API never sends an email in its place). A write through an access token adds "via token <token>".
export function byline(entry: Author, meId: number): string {
  if (entry.updatedBy === null) return "";
  const token = entry.updatedByTokenName;
  if (entry.updatedBy === meId) return token ? t("list.byYouViaToken", { token }) : t("list.byYou");
  if (!entry.updatedByName) return viaToken("", token);
  return t("list.byName", { name: viaToken(entry.updatedByName, token) });
}

// "Last changed 2026-11-02 11:30 by Alex".
export function changedLine(entry: Pick<Entry, "updatedAt"> & Author, meId: number): string {
  return t("editor.updated", { when: formatDateTime(entry.updatedAt), by: byline(entry, meId) }).trim();
}
