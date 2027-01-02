import { blogAuthorFieldsSchema, blogPostFieldsSchema, codeSchema, dividerSchema, headingSchema, heroSchema, pageFieldsSchema, paragraphSchema, quoteSchema } from "./schemas";

export const siteA = { id: 1, name: "site.test", host: "site.test", roleName: "Admin" };
export const siteB = { id: 2, name: "studio", host: "studio.test", roleName: "Editor" };

export function meOf(sites = [siteA]) {
  return { id: 7, email: "alex@site.test", name: "Alex Doe", isOwner: false, sites };
}

export const allPerms = { create: true, delete: true, edit: true, editOwn: true, publish: true };

type Area = "main" | "site" | "workspace";
type Item = { id: string; label: string; route: string; group?: string; icon?: string; badge?: { count: number; label: string; route: string } };
type Section = { id: string; label: string; area: Area; items: Item[]; groups?: { id: string; label: string }[] };

const sectionLabels: Record<string, { label: string; area: Area }> = {
  content: { label: "Content", area: "main" },
  media: { label: "Media", area: "main" },
  messages: { label: "Inbox", area: "main" },
  "site.general": { label: "General", area: "site" },
  "site.look": { label: "Look", area: "site" },
  "site.search": { label: "Search", area: "site" },
  "site.access": { label: "Access", area: "site" },
  workspace: { label: "Workspace", area: "workspace" },
};

// The manifest's section with this id; one the fixture lacks is added (in the core's label and area).
export function sectionIn(m: { sections: Section[] }, id: string): Section {
  const found = m.sections.find((s) => s.id === id);
  if (found) return found;
  const meta = sectionLabels[id] ?? { label: id, area: "site" as const };
  const section: Section = { id, ...meta, items: [] };
  m.sections.push(section);
  return section;
}

export function manifestOf(siteId = 1, withSettings = false, perms: Partial<typeof allPerms> = {}) {
  const sections: Section[] = [
    { id: "content", label: "Content", area: "main", items: [{ id: "pages", label: "Pages", route: "/c/pages", group: "types" }] },
  ];
  if (withSettings) {
    sections.push(
      { id: "site.access", label: "Access", area: "site", items: [{ id: "people", label: "People", route: "/settings/people" }] },
      { id: "workspace", label: "Workspace", area: "workspace", items: [{ id: "roles", label: "Roles", route: "/settings/roles" }] },
    );
  }
  return {
    site: {
      id: siteId, name: siteId === 1 ? "site.test" : "studio", hosts: [], defaultLocale: "en", urlMode: "unprefixed",
      readyNotice: false, themes: [{ id: "default", name: "Default" }],
    },
    permissions: ["pages.create"],
    sections,
    collections: {
      pages: {
        label: "Pages",
        blocks: {
          paragraph: { label: "Paragraph", schema: paragraphSchema },
          heading: { label: "Heading", schema: headingSchema },
          hero: { label: "Hero", schema: heroSchema },
          quote: { label: "Quote", schema: quoteSchema },
          code: { label: "Code", schema: codeSchema },
          divider: { label: "Divider", schema: dividerSchema },
        },
        fields: pageFieldsSchema,
        fixedSlugs: ["home"],
        titleField: "title",
        perms: { ...allPerms, ...perms },
        labels: { singular: "pages.singular", plural: "pages.plural", new: "pages.new", empty: "pages.empty", emptyBody: "pages.empty.body" },
      },
    },
    // pages' strings (openholm.com/modules/pages/strings/en.json).
    strings: {
      "pages.singular": "Page",
      "pages.plural": "Pages",
      "pages.new": "New page",
      "pages.empty": "No pages yet",
      "pages.empty.body": "Create the first page and it will show up here.",
      "pages.field.title": "Title",
      "pages.field.description": "Description",
    },
  };
}

// An entry as the collection API answers it.
export function entryOf(over: Record<string, unknown> = {}) {
  return {
    id: "e1",
    locale: "en",
    slug: "about",
    status: "draft",
    title: "About",
    fields: { title: "About" },
    blocks: [],
    createdBy: 7,
    updatedBy: 7,
    createdByName: "Alex Doe",
    updatedByName: "Alex Doe",
    updatedByToken: null,
    updatedByTokenName: "",
    createdAt: "2026-11-01T10:00:00Z",
    updatedAt: "2026-11-02T11:30:00Z",
    publishedAt: null,
    version: "v1",
    docId: "d1",
    live: null,
    changed: false,
    issues: [],
    publishedVersion: 0,
    lastPublishedAt: null,
    ...over,
  };
}

// A site with the blog (openholm.com/modules/blog): uk is the default language, en a translation; the site time zone is Kyiv.
export function blogManifestOf(over: { timeZone?: string } = {}) {
  const m = manifestOf(1);
  // A post has blocks; an author has none (manifest hasBlocks). Both have a preview and addresses under /blog.
  const blog = (label: string, name: string, fields: unknown, listFields: string[], addressBase: string) => ({
    label,
    blocks: {},
    fields,
    fixedSlugs: [],
    titleField: "title",
    descriptionField: name === "post" ? "summary" : "",
    perms: { ...allPerms },
    labels: { singular: `blog.${name}.singular`, plural: `blog.${name}.plural` },
    listFields,
    preview: true,
    hasBlocks: name === "post",
    addressBase,
  });
  return {
    ...m,
    site: { ...m.site, defaultLocale: "uk", timeZone: over.timeZone ?? "Europe/Kyiv" },
    collections: {
      ...m.collections,
      "blog.post": blog("Posts", "post", blogPostFieldsSchema, ["tags", "category", "author"], "/blog/"),
      "blog.author": blog("Authors", "author", blogAuthorFieldsSchema, [], "/blog/author/"),
    },
    // blog's strings (openholm.com/modules/blog/strings/en.json).
    strings: {
      ...m.strings,
      "blog.post.singular": "Post",
      "blog.post.plural": "Posts",
      "blog.author.singular": "Author",
      "blog.author.plural": "Authors",
      "blog.field.summary": "Summary",
      "blog.field.summary.placeholder": "Add a summary (optional)",
      "blog.field.summary.help": "Shown on the post's cards and in RSS, and as its meta description.",
    },
  };
}
