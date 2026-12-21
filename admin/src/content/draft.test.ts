import { describe, expect, it } from "vitest";
import { blogPostFieldsSchema, pageFieldsSchema, projectFieldsSchema } from "../test/schemas";
import { docFields } from "./draft";
import { seoIssues } from "./SeoPanel";

describe("docFields meta description", () => {
  it("pages: description, also when the type names none", () => {
    for (const named of ["", "description"]) {
      const doc = docFields(pageFieldsSchema, "title", named);
      expect(doc.lead).toEqual({ name: "description", label: "", placeholder: "", hint: "" });
      expect(doc.meta).toEqual({ name: "description", label: "Description" });
    }
  });

  it("projects: the summary field, which stays in the panel's form", () => {
    const doc = docFields(projectFieldsSchema, "title", "summary");
    expect(doc.lead).toBeNull();
    expect(doc.meta).toEqual({ name: "summary", label: "Summary" });
    expect(Object.keys((doc.rest?.["properties"] ?? {}) as object)).toEqual(["summary", "role"]);
  });

  it("a field marked as the lead (a post's summary) is the canvas's, not the panel's", () => {
    const doc = docFields(blogPostFieldsSchema, "title", "summary");
    expect(doc.lead?.name).toBe("summary");
    expect(doc.meta).toEqual({ name: "summary", label: "Summary" });
    expect(Object.keys((doc.rest?.["properties"] ?? {}) as object)).not.toContain("summary");
  });

  it("no such string field: none, so the SEO section never writes a field the type forbids", () => {
    expect(docFields(projectFieldsSchema, "title").meta).toBeNull();
    expect(docFields(projectFieldsSchema, "title", "lead").meta).toBeNull();
    expect(docFields(projectFieldsSchema, "title", "seo").meta).toBeNull();
  });
});

describe("seoIssues", () => {
  it("counts a missing description only when the type has a field for it", () => {
    expect(seoIssues("", {})).toBe(1);
    expect(seoIssues("", {}, false)).toBe(0);
    expect(seoIssues("", { "/fields/seo/title": "Too long" }, false)).toBe(1);
  });
});
