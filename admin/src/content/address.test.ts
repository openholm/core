import { describe, expect, it } from "vitest";
import { addressHead, addressWith, hasHome, prefixOf } from "./address";

describe("prefixOf", () => {
  it("has no prefix for the default language of an unprefixed site", () => {
    expect(prefixOf("en", "en")).toBe("");
    expect(prefixOf("en", "en", "unprefixed")).toBe("");
    expect(prefixOf("", "en")).toBe("");
  });

  it("prefixes the other languages of an unprefixed site", () => {
    expect(prefixOf("uk", "en")).toBe("/uk");
    expect(prefixOf("uk", "en", "unprefixed")).toBe("/uk");
  });

  it("prefixes every language of a prefixed site", () => {
    expect(prefixOf("en", "en", "prefixed")).toBe("/en");
    expect(prefixOf("uk", "en", "prefixed")).toBe("/uk");
  });

  it("starts a new address behind the prefix on a prefixed site", () => {
    const src = { savedSlug: "", locale: "en", defaultLocale: "en", urlMode: "prefixed" as const };
    expect(addressHead(src)).toBe("/en/");
    expect(addressWith({ ...src, base: "/blog/" }, "hello")).toBe("/en/blog/hello");
    expect(addressWith({ ...src, urlMode: "unprefixed" }, "hello")).toBe("/hello");
  });
});

describe("the home page", () => {
  const src = { address: "/uk/about", savedSlug: "about", locale: "uk", defaultLocale: "en" };

  it("is the language root when the type holds it", () => {
    expect(addressWith({ ...src, home: true }, "home")).toBe("/uk/");
    expect(addressWith({ savedSlug: "", locale: "en", defaultLocale: "en", base: "/", home: true }, "home")).toBe("/");
    expect(addressWith({ ...src, home: true }, "homes")).toBe("/uk/homes");
  });

  it("is an ordinary address in another type", () => {
    expect(addressWith({ savedSlug: "", locale: "en", defaultLocale: "en", base: "/blog/" }, "home")).toBe("/blog/home");
    expect(hasHome({ fixedSlugs: [] })).toBe(false);
    expect(hasHome({ fixedSlugs: ["home"] })).toBe(true);
  });
});
