import { afterEach, describe, expect, it, vi } from "vitest";
import { t, tOr } from "./t";

afterEach(() => {
  vi.restoreAllMocks();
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
});
