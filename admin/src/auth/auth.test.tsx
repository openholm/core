import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { manifestOf, meOf } from "../test/fixtures";
import { json, mockApi, noContent, problem } from "../test/mockApi";
import { renderApp } from "../test/renderApp";

beforeEach(() => localStorage.clear());
afterEach(() => vi.unstubAllGlobals());

// A session flag the sign-in, reset and invite handlers flip.
function backend(extra: Record<string, () => Response> = {}, hasUsers = true) {
  let signedIn = false;
  const api = mockApi({
    "GET /auth/state": () => json({ hasUsers, signedIn }),
    "GET /me": () => json(meOf()),
    "GET /sites/1/manifest": () => json(manifestOf()),
    "POST /auth/sign-in": () => {
      signedIn = true;
      return noContent();
    },
    "POST /auth/reset": () => {
      signedIn = true;
      return noContent();
    },
    "POST /auth/invite": () => {
      signedIn = true;
      return noContent();
    },
    ...extra,
  });
  return api;
}

describe("sign-in", () => {
  it("shows NoUsers when there are no users", async () => {
    backend({}, false);
    renderApp("/");
    expect(await screen.findByText(/openholm user create --email you@example.com --owner/)).toBeTruthy();
    expect(screen.getByText(/make user-create EMAIL=/)).toBeTruthy();
  });

  it("signs in and lands on Pages", async () => {
    const api = backend();
    renderApp("/");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Email"), "alex@site.test");
    await user.type(screen.getByLabelText("Password"), "correct horse battery");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("heading", { name: "Pages" })).toBeTruthy();
    expect(api.bodies["POST /auth/sign-in"]).toEqual([{ email: "alex@site.test", password: "correct horse battery" }]);
  });

  it("names the product Openholm, with its mark", async () => {
    backend({});
    renderApp("/sign-in");
    const brand = (await screen.findByText("Openholm")).closest("header")!;
    expect(brand.textContent).toBe("OOpenholm" + window.location.host);
  });

  it("shows the wrong-credentials message", async () => {
    backend({ "POST /auth/sign-in": () => problem(401, "bad_credentials") });
    renderApp("/sign-in");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Email"), "alex@site.test");
    await user.type(screen.getByLabelText("Password"), "nope");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect((await screen.findByRole("alert")).textContent).toContain("Email or password is incorrect.");
  });

  it("shows the throttling message on 429", async () => {
    backend({ "POST /auth/sign-in": () => problem(429, "throttled", {}, { "Retry-After": "240" }) });
    renderApp("/sign-in");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Email"), "alex@site.test");
    await user.type(screen.getByLabelText("Password"), "nope");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain("sign-in slows down");
    expect(alert.textContent).toContain("240 seconds");
  });

  it("explains how to get a reset link", async () => {
    backend();
    renderApp("/sign-in");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Forgot password?" }));
    expect(screen.getByText(/ask an admin of your site/i)).toBeTruthy();
    expect(screen.getByText(/make user-reset EMAIL=/)).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Back to sign in" }));
    expect(screen.getByLabelText("Email")).toBeTruthy();
  });

  it("mails a reset link when the installation sends mail", async () => {
    const api = backend({ "GET /auth/state": () => json({ hasUsers: true, signedIn: false, mail: true }), "POST /auth/forgot": () => noContent() });
    renderApp("/sign-in");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Email"), "alex@site.test");
    await user.click(screen.getByRole("button", { name: "Forgot password?" }));
    // The address typed on the sign-in form is carried over.
    expect((screen.getByLabelText("Email") as HTMLInputElement).value).toBe("alex@site.test");
    expect(screen.queryByText(/make user-reset/)).toBeNull();
    await user.click(screen.getByRole("button", { name: "Send reset link" }));
    expect(await screen.findByRole("heading", { name: "Check your e-mail" })).toBeTruthy();
    expect(api.bodies["POST /auth/forgot"]).toEqual([{ email: "alex@site.test" }]);
    expect(screen.getByRole("status").textContent).toBe(
      "If there’s an account for alex@site.test, a link to set a new password is on its way. It works for 1 hour.",
    );
    expect(screen.getByText("Nothing arrived? Check spam, or ask an admin of your site to reset the password for you.")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Back to sign in" }));
    expect(screen.getByRole("heading", { name: "Sign in" })).toBeTruthy();
  });

  it("asks for an address before sending a reset link", async () => {
    const api = backend({ "GET /auth/state": () => json({ hasUsers: true, signedIn: false, mail: true }) });
    renderApp("/sign-in");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Forgot password?" }));
    await user.click(screen.getByRole("button", { name: "Send reset link" }));
    expect((await screen.findByRole("alert")).textContent).toContain("Enter your email.");
    expect(api.count("POST /auth/forgot")).toBe(0);
  });
});

describe("reset", () => {
  it("reset sets the password and signs in", async () => {
    const api = backend();
    renderApp("/reset?token=tok123");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("New password"), "a brand new passphrase");
    await user.click(screen.getByRole("button", { name: "Set password and sign in" }));
    expect(await screen.findByRole("heading", { name: "Pages" })).toBeTruthy();
    expect(api.bodies["POST /auth/reset"]).toEqual([{ token: "tok123", password: "a brand new passphrase" }]);
  });

  it("reads the auth state again after a link sign-in, so the mail flag is not lost", async () => {
    // A reset page never read /auth/state, so there is no cached mail flag to keep.
    const api = backend({ "GET /auth/state": () => json({ hasUsers: true, signedIn: true, mail: true }) });
    renderApp("/reset?token=tok123");
    const user = userEvent.setup();
    expect(api.count("GET /auth/state")).toBe(0);
    await user.type(await screen.findByLabelText("New password"), "a brand new passphrase");
    await user.click(screen.getByRole("button", { name: "Set password and sign in" }));
    expect(await screen.findByRole("heading", { name: "Pages" })).toBeTruthy();
    await waitFor(() => expect(api.count("GET /auth/state")).toBeGreaterThan(0));
  });

  it("refuses a short password before calling the server", async () => {
    const api = backend();
    renderApp("/reset?token=tok123");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("New password"), "short");
    await user.click(screen.getByRole("button", { name: "Set password and sign in" }));
    expect(await screen.findByText("Use at least 12 characters.")).toBeTruthy();
    expect(api.count("POST /auth/reset")).toBe(0);
  });

  it("says so when the link is no longer valid", async () => {
    backend({ "POST /auth/reset": () => problem(400, "token_invalid") });
    renderApp("/reset?token=old");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("New password"), "a brand new passphrase");
    await user.click(screen.getByRole("button", { name: "Set password and sign in" }));
    expect((await screen.findByRole("alert")).textContent).toContain("expired or was already used");
  });
});

describe("invite", () => {
  it("invite shows site and role and creates the account", async () => {
    const api = backend({
      "GET /auth/invite": () => json({ email: "kate@studio.test", siteName: "site.test", roleName: "Editor" }),
    });
    renderApp("/invite?token=inv1");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { name: "Join site.test" })).toBeTruthy();
    expect(screen.getByText(/Editor/)).toBeTruthy();
    expect((screen.getByLabelText("Email") as HTMLInputElement).value).toBe("kate@studio.test");
    await user.type(screen.getByLabelText("Your name"), "Kate Morgan");
    await user.type(screen.getByLabelText("Choose a password"), "twelve chars+ ok");
    await user.click(screen.getByRole("button", { name: "Create account and join" }));
    await waitFor(() => expect(api.count("POST /auth/invite")).toBe(1));
    expect(api.bodies["POST /auth/invite"]).toEqual([{ token: "inv1", name: "Kate Morgan", password: "twelve chars+ ok" }]);
    expect(await screen.findByRole("heading", { name: "Pages" })).toBeTruthy();
  });

  it("shows no invalid-link message after a successful accept", async () => {
    let spent = false;
    const api = backend({
      // The session exists once the link is spent; the state is read again after the sign-in.
      "GET /auth/state": () => json({ hasUsers: true, signedIn: spent }),
      "GET /auth/invite": () => (spent ? problem(400, "token_invalid") : json({ email: "kate@studio.test", siteName: "site.test", roleName: "Editor" })),
      "POST /auth/invite": () => {
        spent = true;
        return noContent();
      },
    });
    renderApp("/invite?token=inv1");
    const seen: string[] = [];
    const watch = new MutationObserver(() => {
      if (document.body.textContent?.includes("expired or was already used")) seen.push("invalid");
    });
    watch.observe(document.body, { childList: true, subtree: true, characterData: true });
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Your name"), "Kate Morgan");
    await user.type(screen.getByLabelText("Choose a password"), "twelve chars+ ok");
    await user.click(screen.getByRole("button", { name: "Create account and join" }));
    await waitFor(() => expect(api.count("POST /auth/invite")).toBe(1));
    await screen.findByRole("heading", { name: "Pages" });
    watch.disconnect();
    expect(seen).toEqual([]);
    expect(api.count("GET /auth/invite")).toBe(1); // the spent link is never asked about again
  });

  it("explains a revoked invite", async () => {
    backend({ "GET /auth/invite": () => problem(409, "invite_revoked") });
    renderApp("/invite?token=inv1");
    expect((await screen.findByRole("alert")).textContent).toContain("withdrawn");
  });
});
