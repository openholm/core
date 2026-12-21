import { screen } from "@testing-library/react";
import { entryOf, manifestOf, meOf } from "../../test/fixtures";
import { json, mockApi } from "../../test/mockApi";

type Routes = Parameters<typeof mockApi>[0];

const lang = (locale: string, status: string, extra: Record<string, unknown> = {}) => ({
  locale,
  id: status === "missing" ? "" : `${locale}-id`,
  status,
  changed: false,
  outdated: false,
  ...extra,
});

// Pages of a two-language site (en default, uk): Home, About (live), Services (draft, uk missing), Old news
// (unpublished), Contacts (no en entry).
export const pageRows = () => [
  entryOf({ id: "h", docId: "dh", title: "Home", slug: "home", address: "/", status: "published", updatedAt: "2026-12-01T10:00:00Z", publishedAt: "2026-01-01T10:00:00Z", live: { slug: "home" }, languages: [lang("en", "published"), lang("uk", "published")] }),
  entryOf({ id: "a", docId: "da", title: "About", slug: "about", address: "/about", status: "published", updatedAt: "2026-12-10T10:00:00Z", publishedAt: "2026-01-01T10:00:00Z", live: { slug: "about" }, createdByName: "Olena Melnyk", languages: [lang("en", "published"), lang("uk", "draft")] }),
  entryOf({ id: "s", docId: "ds", title: "Services", slug: "services", address: "/services", status: "draft", updatedAt: "2026-12-13T10:00:00Z", languages: [lang("en", "draft"), lang("uk", "missing")] }),
  entryOf({ id: "o", docId: "do", title: "Old news", slug: "old-news", address: "/old-news", status: "draft", publishedAt: "2026-05-01T10:00:00Z", updatedAt: "2026-06-01T10:00:00Z", languages: [lang("en", "draft"), lang("uk", "published", { outdated: true })] }),
  entryOf({ id: "", docId: "dc", title: "Контакти", slug: "", address: "", status: "missing", updatedAt: "", languages: [lang("en", "missing"), lang("uk", "draft")] }),
];

export function signedIn(extra: Routes = {}, rows = pageRows()) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(manifestOf(1)),
    "GET /sites/1/collections/pages/entries": () => json(rows),
    "GET /sites/1/views": () => json([]),
    ...extra,
  });
}

export const rowTitles = () =>
  screen
    .getAllByRole("row")
    .slice(1)
    .map((r) => r.querySelector("a")?.textContent ?? r.textContent);

