import { describe, expect, it } from "vitest";
import { slugify } from "./draft";

// The vectors of the server's TestMake (openholm.com/core/slug/slug_test.go): the admin and slug.Make give one address.
describe("slugify, one table with the server (slug.Make)", () => {
  const cases: [string, string, number | undefined, string][] = [
    ["Ukrainian", "Про мене", undefined, "pro-mene"],
    ["Ukrainian with punctuation", "Щоденник: Їжак!", undefined, "shchodennyk-izhak"],
    ["Latin inside Cyrillic", "Go generics через рік", undefined, "go-generics-cherez-rik"],
    ["Russian letters, ё is io, ъ is dropped", "Ёлка ъ", undefined, "iolka"],
    ["accents", "Café Crème", undefined, "cafe-creme"],
    ["only separators", "  --- ", undefined, ""],
    ["empty", "", undefined, ""],
    ["cut at a word", "abc def", 4, "abc"],
    ["cut inside a word", "abcdef", 4, "abcd"],
  ];
  for (const [name, input, max, want] of cases) {
    it(name, () => {
      expect(max === undefined ? slugify(input) : slugify(input, max)).toBe(want);
    });
  }

  it("caps at 80 by default, without a trailing hyphen", () => {
    const got = slugify("ab ".repeat(60));
    expect(got.length).toBeLessThanOrEqual(80);
    expect(got.endsWith("-")).toBe(false);
    expect(got.startsWith("ab-ab-")).toBe(true);
  });

  it("max 0 means no limit", () => {
    expect(slugify("abc ".repeat(40), 0).length).toBeGreaterThan(80);
  });

  it("drops apostrophes inside a word and keeps the digits", () => {
    expect(slugify("З'їзд 2026")).toBe("zizd-2026");
    expect(slugify("Ґанок")).toBe("ganok");
  });
});
