import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { SITE_KEY } from "../shell/site";
import { setProductName, t } from "../i18n/t";
import { applyInstallationBrand, applySiteBrand, applyStoredSiteBrand, SITE_BRAND_KEY, type SiteBrandRecord } from "./apply";
import { tokensCss } from "./css";
import { derive, passesDark } from "./derive";
import vectors from "./derive.vectors.json";

describe("derive", () => {
  it("equals every vector Go writes", () => {
    expect(vectors.length).toBeGreaterThan(0);
    for (const v of vectors) {
      const got = derive(v.accent, v.accentDark);
      expect(got, `${v.accent}/${v.accentDark}`).toEqual({
        light: v.light,
        dark: v.dark,
        adjustedLight: v.adjustedLight,
        adjustedDark: v.adjustedDark,
      });
    }
  });

  it("emits nothing when no colour is set", () => {
    expect(derive("", "")).toBeNull();
    expect(derive("teal", "#12")).toBeNull();
  });

  it("refuses a dark accent that is too dark for the dark theme", () => {
    expect(passesDark("#000000")).toBe(false);
    expect(passesDark("#4cc3cb")).toBe(true);
    expect(passesDark("nope")).toBe(false);
  });
});

// Pinned to the string core/brand/derive_test.go (TestCSS) pins.
const goCSS = `html[data-theme="light"], html[data-theme="system"] {
  --openholm-color-accent: #0a6f78;
  --openholm-color-accent-soft: #d1f3f6;
  --openholm-color-focus: #0a6f78;
  --openholm-color-focus-on-ink: #4ea2ab;
  --openholm-color-on-accent: #ffffff;
}
html[data-theme="dark"] {
  --openholm-color-accent: #4ea2ab;
  --openholm-color-accent-soft: #02353a;
  --openholm-color-focus: #4ea2ab;
  --openholm-color-focus-on-ink: #0a6f78;
  --openholm-color-on-accent: #101113;
}
@media (prefers-color-scheme: dark) {
  html[data-theme="system"] {
    --openholm-color-accent: #4ea2ab;
    --openholm-color-accent-soft: #02353a;
    --openholm-color-focus: #4ea2ab;
    --openholm-color-focus-on-ink: #0a6f78;
    --openholm-color-on-accent: #101113;
  }
}
`;

describe("tokensCss", () => {
  it("is byte-equal to the Go output", () => {
    const tokens = derive("#0a6f78", "")!;
    expect(tokensCss(tokens.light, tokens.dark)).toBe(goCSS);
  });
});

const info = { name: "", logoHasName: false, signInNote: "", logo: null, logoDark: null, favicon: null };

function icons() {
  return document.head.querySelectorAll('link[rel="icon"]');
}

describe("applyInstallationBrand", () => {
  beforeEach(() => {
    document.title = "Openholm admin";
  });
  afterEach(() => {
    applyInstallationBrand(info);
    setProductName("");
  });

  it("sets the title, one icon and the product name", () => {
    applyInstallationBrand({ ...info, name: "Acme", favicon: "/api/brand/favicon?v=1" });
    expect(document.title).toBe("Acme");
    expect(icons()).toHaveLength(1);
    expect(icons()[0]!.getAttribute("href")).toBe("/api/brand/favicon?v=1");
    expect(t("tokens.dialog.intro")).toContain("Acme");
    // A second call replaces the icon rather than adding one.
    applyInstallationBrand({ ...info, name: "Acme", favicon: "/api/brand/favicon?v=2" });
    expect(icons()).toHaveLength(1);
    expect(icons()[0]!.getAttribute("href")).toBe("/api/brand/favicon?v=2");
  });

  it("leaves the page as it is with nothing set", () => {
    applyInstallationBrand(info);
    expect(document.title).toBe("Openholm admin");
    expect(icons()).toHaveLength(0);
  });

  it("restores the title and drops the icon when the brand is cleared", () => {
    applyInstallationBrand({ ...info, name: "Acme", favicon: "/x" });
    applyInstallationBrand(info);
    expect(document.title).toBe("Openholm admin");
    expect(icons()).toHaveLength(0);
    expect(t("tokens.dialog.intro")).toContain("Openholm");
  });
});

const rec: SiteBrandRecord = { site: 3, css: "html[data-theme=\"dark\"] { --x: 1; }\n", logoHasName: false, workspace: ["/sites", "/people"] };

function siteStyles() {
  return document.head.querySelectorAll("style#openholm-site-brand");
}

describe("site brand", () => {
  afterEach(() => {
    applySiteBrand(null);
    window.localStorage.clear();
  });

  it("keeps one style, last in the head, across repeated calls", () => {
    applySiteBrand(rec);
    document.head.appendChild(document.createElement("meta"));
    applySiteBrand({ ...rec, css: "b {}" });
    expect(siteStyles()).toHaveLength(1);
    expect(document.head.lastElementChild).toBe(siteStyles()[0]);
    expect(siteStyles()[0]!.textContent).toBe("b {}");
  });

  it("removes the style on null", () => {
    applySiteBrand(rec);
    applySiteBrand(null);
    expect(siteStyles()).toHaveLength(0);
  });

  it("applies the stored record for the stored site", () => {
    window.localStorage.setItem(SITE_BRAND_KEY, JSON.stringify(rec));
    window.localStorage.setItem(SITE_KEY, "3");
    applyStoredSiteBrand("/pages");
    expect(siteStyles()).toHaveLength(1);
  });

  it("skips a Workspace path, one below it included", () => {
    window.localStorage.setItem(SITE_BRAND_KEY, JSON.stringify(rec));
    window.localStorage.setItem(SITE_KEY, "3");
    applyStoredSiteBrand("/sites");
    applyStoredSiteBrand("/people/7");
    expect(siteStyles()).toHaveLength(0);
    applyStoredSiteBrand("/sites-extra");
    expect(siteStyles()).toHaveLength(1);
  });

  it("skips the pre-session routes, which always show the installation's brand", () => {
    window.localStorage.setItem(SITE_BRAND_KEY, JSON.stringify(rec));
    window.localStorage.setItem(SITE_KEY, "3");
    for (const path of ["/sign-in", "/reset", "/invite"]) applyStoredSiteBrand(path);
    expect(siteStyles()).toHaveLength(0);
  });

  it("skips a record of another site", () => {
    window.localStorage.setItem(SITE_BRAND_KEY, JSON.stringify(rec));
    window.localStorage.setItem(SITE_KEY, "4");
    applyStoredSiteBrand("/pages");
    expect(siteStyles()).toHaveLength(0);
  });

  it("ignores a damaged record", () => {
    window.localStorage.setItem(SITE_BRAND_KEY, "{not json");
    window.localStorage.setItem(SITE_KEY, "3");
    applyStoredSiteBrand("/pages");
    expect(siteStyles()).toHaveLength(0);
  });
});
