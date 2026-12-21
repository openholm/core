import { screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { json, mockApi } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

afterEach(() => vi.unstubAllGlobals());

describe("App", () => {
  it("renders the sign-in form at /sign-in", async () => {
    mockApi({ "GET /auth/state": () => json({ hasUsers: true, signedIn: false }) });
    renderApp("/sign-in");
    expect(await screen.findByRole("heading", { name: "Sign in" })).toBeTruthy();
  });

  it("serves the component kit at /_kit in dev", async () => {
    renderApp("/_kit");
    expect(await screen.findByRole("heading", { name: "Component kit" })).toBeTruthy();
  });

  it("sends a signed-out visitor from the shell to sign-in", async () => {
    mockApi({ "GET /auth/state": () => json({ hasUsers: true, signedIn: false }) });
    renderApp("/c/pages/7");
    expect(await screen.findByRole("heading", { name: "Sign in" })).toBeTruthy();
  });
});
