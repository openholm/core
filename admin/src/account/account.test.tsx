import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { manifestOf, meOf } from "../test/fixtures";
import { json, mockApi, noContent, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

type Routes = Parameters<typeof mockApi>[0];

function signedIn(extra: Routes) {
  return mockApi({
    "GET /auth/state": () => json({ hasUsers: true, signedIn: true }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(manifestOf(1)),
    ...extra,
  });
}

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

function fillPassword(current: string, next: string) {
  fireEvent.change(screen.getByLabelText(/^Current password/), { target: { value: current } });
  fireEvent.change(screen.getByLabelText(/^New password/), { target: { value: next } });
  fireEvent.click(screen.getByRole("button", { name: "Change password" }));
}

describe("my account", () => {
  it("saves the name", async () => {
    const api = signedIn({ "PUT /me": () => json({ ...meOf(), name: "Alex K" }) });
    renderApp("/account");
    const name = (await screen.findByLabelText("Name")) as HTMLInputElement;
    expect(name.value).toBe("Alex Doe");
    fireEvent.change(name, { target: { value: "Alex K" } });
    fireEvent.click(screen.getByRole("button", { name: "Save name" }));
    await waitFor(() => expect(api.bodies["PUT /me"]).toEqual([{ name: "Alex K" }]));
    await screen.findByText("Name saved.");
  });

  it("change password requires current password", async () => {
    const api = signedIn({ "PUT /me/password": () => noContent() });
    renderApp("/account");
    await screen.findByLabelText(/^Current password/);
    fillPassword("", "a-long-enough-password");
    await screen.findByText("Enter your current password.");
    expect(api.count("PUT /me/password")).toBe(0);
  });

  it("checks the new password length before asking the server", async () => {
    const api = signedIn({ "PUT /me/password": () => noContent() });
    renderApp("/account");
    await screen.findByLabelText(/^Current password/);
    expect(screen.getByText("At least 12 characters.")).toBeTruthy();
    fillPassword("old-password-123", "short");
    await screen.findByText("Use at least 12 characters.");
    expect(api.count("PUT /me/password")).toBe(0);
  });

  it("changes the password and clears the form", async () => {
    const api = signedIn({ "PUT /me/password": () => noContent() });
    renderApp("/account");
    await screen.findByLabelText(/^Current password/);
    fillPassword("old-password-123", "a-long-enough-password");
    await waitFor(() => expect(api.bodies["PUT /me/password"]).toEqual([{ current: "old-password-123", password: "a-long-enough-password" }]));
    await screen.findByText("Password changed.");
    expect((screen.getByLabelText(/^Current password/) as HTMLInputElement).value).toBe("");
  });

  it("shows a wrong current password on its field", async () => {
    signedIn({
      "PUT /me/password": () => problem(400, "wrong_password", { errors: [{ location: "/current", message: "current password is wrong" }] }),
    });
    renderApp("/account");
    await screen.findByLabelText(/^Current password/);
    fillPassword("nope", "a-long-enough-password");
    await screen.findByText("The current password is not right.");
  });

  it("explains throttling with the wait", async () => {
    signedIn({ "PUT /me/password": () => problem(429, "too_many_attempts", {}, { "Retry-After": "120" }) });
    renderApp("/account");
    await screen.findByLabelText(/^Current password/);
    fillPassword("nope", "a-long-enough-password");
    await screen.findByText(/Try again in 120 seconds/);
  });

  it("sign out other devices reports the count", async () => {
    const api = signedIn({ "POST /me/sessions/revoke-others": () => json({ revoked: 2 }) });
    renderApp("/account");
    fireEvent.click(await screen.findByRole("button", { name: "Sign out other devices" }));
    const confirm = await screen.findByRole("dialog", { name: "Sign out other devices?" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Sign out other devices" }));
    await screen.findByText("Signed out 2 other devices.");
    expect(api.count("POST /me/sessions/revoke-others")).toBe(1);
  });

  it("says when no other device was signed in", async () => {
    signedIn({ "POST /me/sessions/revoke-others": () => json({ revoked: 0 }) });
    renderApp("/account");
    fireEvent.click(await screen.findByRole("button", { name: "Sign out other devices" }));
    const confirm = await screen.findByRole("dialog", { name: "Sign out other devices?" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Sign out other devices" }));
    await screen.findByText("No other devices were signed in.");
  });
});
