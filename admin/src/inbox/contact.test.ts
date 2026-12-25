import { describe, expect, it } from "vitest";
import type { Message } from "./api";
import { mailHref, phoneOf, telHref } from "./contact";

describe("contact links", () => {
  it("a phone number keeps its digits and a leading plus", () => {
    expect(telHref("+380 (00) 000-00-00")).toBe("tel:+380000000000");
    expect(telHref("00 380 1")).toBe("tel:003801");
    expect(telHref("call me")).toBeNull();
    // "+" only in front.
    expect(telHref("12+34")).toBe("tel:1234");
  });

  it("an address never adds mail headers", () => {
    expect(mailHref("maria@example.com")).toBe("mailto:maria@example.com");
    expect(mailHref("a@b.c?bcc=x@y.z")).toBe("mailto:a@b.c%3Fbcc%3Dx@y.z");
    expect(mailHref("no address")).toBeNull();
  });

  it("the number to call is the first usable phone field", () => {
    const of = (...fields: [string, string][]) => phoneOf({ fields: fields.map(([type, value], i) => ({ key: `f${i}`, label: "", type, value })) } as unknown as Message);
    expect(of(["text", "050 111"], ["phone", "later"], ["phone", "050 222"])).toBe("tel:050222");
    expect(of(["text", "050 111"])).toBeNull();
  });
});
