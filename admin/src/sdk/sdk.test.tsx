import { useQuery } from "@tanstack/react-query";
import { describe, expect, it } from "vitest";
import { defineExtension, SDK_VERSION, useAdmin, useApi } from "./index";
import * as sdk from "./index";
import { FakeProblem, renderExtension, screen } from "./test";

function Who() {
  const { site, me, lang, can } = useAdmin();
  return (
    <p>
      {site.name}|{site.locales.join(",")}|{site.timeZone}|{me.name}|{lang}|{String(can("seo.redirects"))}|{String(can("forms.manage"))}
    </p>
  );
}

function Items() {
  const api = useApi();
  const list = useQuery({ queryKey: ["items"], queryFn: () => api.request<{ name: string }[]>("GET", "/sites/1/items") });
  return <p>{list.data ? list.data.map((i) => i.name).join(",") : list.isError ? "failed" : "loading"}</p>;
}

describe("admin SDK", () => {
  it("stamps an extension with the SDK line", () => {
    const Screen = () => null;
    const ext = defineExtension({ screens: { home: Screen } });
    expect(ext.sdk).toBe("0.1");
    expect(SDK_VERSION).toBe("0.1.1");
    expect(ext.screens?.home).toBe(Screen);
  });

  it("tells the site, the person and the permissions of the manifest", () => {
    renderExtension(<Who />, { manifest: { permissions: ["seo.redirects"] }, lang: "uk" });
    expect(screen.getByText("site.test|en,uk|UTC|Alex Doe|uk|true|false")).toBeTruthy();
  });

  it("calls the fake API through useApi", async () => {
    const { api } = renderExtension(<Items />, { api: { "GET /sites/1/items": [{ name: "a" }, { name: "b" }] } });
    expect(await screen.findByText("a,b")).toBeTruthy();
    expect(api.calls).toEqual(["GET /sites/1/items"]);
  });

  it("answers a fake problem as an ApiError", async () => {
    renderExtension(<Items />, { api: { "GET /sites/1/items": new FakeProblem(422, "invalid") } });
    expect(await screen.findByText("failed")).toBeTruthy();
  });

  it("keeps the documented strings", () => {
    expect(sdk.t("area.crumb", { site: "Bakery" })).toBe("Settings · Bakery");
    for (const key of ["list.failed", "common.retry", "ui.cancel"]) expect(sdk.t(key), key).not.toBe(key);
  });

  it("serves the documented surface", () => {
    for (const name of ["Button", "TextField", "Table", "Modal", "useToast", "useConfirm", "t", "formatDateTime", "useLeaveGuard", "PageHead", "frame", "Link", "useNavigate", "adminUrl", "ApiError", "Switch", "Repeater", "control"]) {
      expect(sdk, name).toHaveProperty(name);
    }
    expect(sdk.adminUrl("/x/seo/redirects")).toBe(window.location.origin + "/x/seo/redirects");
  });
});
