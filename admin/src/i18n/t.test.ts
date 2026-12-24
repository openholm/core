import { afterEach, describe, expect, it, vi } from "vitest";
import { setProductName, t, tOr } from "./t";

afterEach(() => {
  vi.restoreAllMocks();
  setProductName("");
});

describe("t", () => {
  it("returns the English string for a known key", () => {
    expect(t("signIn.title")).toBe("Sign in");
  });

  it("interpolates {name} placeholders", () => {
    expect(t("invite.title", { site: "site.test" })).toBe("Join site.test");
    expect(t("invite.title", { site: 42 })).toBe("Join 42");
  });

  it("keeps a placeholder that has no value", () => {
    expect(t("invite.title", {})).toBe("Join {site}");
  });

  it("returns the key for a missing key and warns in dev", () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    expect(t("no.such.key")).toBe("no.such.key");
    expect(warn).toHaveBeenCalledOnce();
  });

  it("never takes an inherited property for a string", () => {
    vi.spyOn(console, "warn").mockImplementation(() => {});
    expect(t("constructor")).toBe("constructor");
    expect(tOr("toString", "fallback")).toBe("fallback");
  });

  it("reads {product} as Openholm until a name is set", () => {
    expect(t("tokens.dialog.intro")).toContain("Openholm");
    expect(t("tokens.dialog.intro")).not.toContain("{product}");
  });

  it("reads {product} as the set name", () => {
    setProductName("Acme");
    const text = t("tokens.dialog.intro");
    expect(text).toContain("Acme");
    expect(text).not.toContain("Openholm");
  });

  it("falls back to Openholm when the name is cleared", () => {
    setProductName("Acme");
    setProductName("");
    expect(t("tokens.dialog.intro")).toContain("Openholm");
  });

  it("lets an explicit product var win", () => {
    setProductName("Acme");
    expect(t("tokens.dialog.intro", { product: "Other" })).toContain("Other");
  });

  it("fills {product} next to other vars", () => {
    setProductName("Acme");
    expect(t("people.invite.sendIt", { date: "2026-12-24 10:00" })).toBe(
      "Send it yourself, by email or chat; Acme does not send email. The link works once, until 2026-12-24 10:00.",
    );
  });
});
