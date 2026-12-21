import { describe, expect, it } from "vitest";
import { addressHead, addressWith, prefixOf } from "./address";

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
