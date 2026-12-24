import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { applyInstallationBrand, applySiteBrand, SITE_BRAND_KEY } from "../brand/apply";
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

  // A backend whose state follows a session flag the reset and sign-out calls flip; the first `failures` reads fail.
  function resetBackend(failures: number) {
    let session = false;
    let reads = 0;
    const api = backend({
      "GET /auth/state": () => (reads++ < failures ? problem(500, "boom") : json({ hasUsers: true, signedIn: session, mail: true })),
      "POST /auth/reset": () => {
        session = true;
        return noContent();
      },
      "POST /auth/sign-out": () => {
        session = false;
        return noContent();
      },
    });
    return api;
  }

  async function resetAndSignOut() {
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("New password"), "a brand new passphrase");
    await user.click(screen.getByRole("button", { name: "Set password and sign in" }));
    expect(await screen.findByRole("heading", { name: "Pages" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Account" }));
    await user.click(screen.getByRole("menuitem", { name: "Sign out" }));
    await user.click(await screen.findByRole("button", { name: "Forgot password?" }));
    expect(screen.getByRole("button", { name: "Send reset link" })).toBeTruthy();
  }

  it("keeps the mail flag the page read for the brand when a link signs in", async () => {
    // The reset page reads /auth/state for the brand, so the sign-in only flips signedIn and keeps mail.
    const api = resetBackend(0);
    renderApp("/reset?token=tok123");
    await resetAndSignOut();
    expect(api.count("GET /auth/state")).toBe(1);
  });

  it("reads the auth state again after a link sign-in when the page could not read it, so the mail flag is not lost", async () => {
    const api = resetBackend(1);
    renderApp("/reset?token=tok123");
    // The failed read leaves nothing cached: the sign-in cannot guess mail and reads the state again.
    await resetAndSignOut();
    expect(api.count("GET /auth/state")).toBe(2);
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

const acme = { name: "Acme", logoHasName: false, signInNote: "", logo: "/api/brand/logo?v=1", logoDark: null, favicon: null };

describe("brand on the sign-in screens", () => {
  // The product name and title are page-wide state: put them back for the tests after.
  afterEach(() => applyInstallationBrand({ name: "", logoHasName: false, signInNote: "", logo: null, logoDark: null, favicon: null }));

  it("shows the installation's logo, name and title", async () => {
    backend({ "GET /auth/state": () => json({ hasUsers: true, signedIn: false, brand: acme }) });
    renderApp("/sign-in");
    const text = await screen.findByText("Acme");
    const img = text.closest("header")!.querySelector("img")!;
    expect(img.getAttribute("src")).toBe("/api/brand/logo?v=1");
    expect(img.getAttribute("alt")).toBe("");
    expect(screen.getByText("Acme")).toBeTruthy();
    expect(screen.queryByText("Openholm")).toBeNull();
    expect(document.title).toBe("Acme");
  });

  it("drops a stored site brand when the session is gone", async () => {
    // A session that ended leaves the last site's look behind; the sign-in screen is the installation's.
    const rec = { site: 3, css: 'html[data-theme="dark"] { --x: 1; }\n', logoHasName: false, workspace: [] };
    localStorage.setItem(SITE_BRAND_KEY, JSON.stringify(rec));
    applySiteBrand(rec);
    backend({ "GET /auth/state": () => json({ hasUsers: true, signedIn: false, brand: acme }) });
    renderApp("/sign-in");
    await screen.findByText("Acme");
    expect(document.head.querySelector("style#openholm-site-brand")).toBeNull();
    expect(localStorage.getItem(SITE_BRAND_KEY)).toBeNull();
  });

  it("shows the first letter of a name with no logo", async () => {
    backend({ "GET /auth/state": () => json({ hasUsers: true, signedIn: false, brand: { ...acme, logo: null } }) });
    renderApp("/sign-in");
    const brand = (await screen.findByText("Acme")).closest("header")!;
    expect(brand.textContent).toBe("AAcme" + window.location.host);
  });

  it("shows the note under the stay-signed-in line, line breaks kept", async () => {
    backend({ "GET /auth/state": () => json({ hasUsers: true, signedIn: false, brand: { ...acme, signInNote: "Support: help@example.com\nMon-Fri" } }) });
    renderApp("/sign-in");
    const stays = await screen.findByText("Stays signed in for 30 days on this device.");
    const note = screen.getByText(/Support: help@example\.com/);
    expect(note.textContent).toBe("Support: help@example.com\nMon-Fri");
    expect(note.className).toContain("noteLines");
    expect(stays.nextElementSibling).toBe(note);
  });

  it("adds nothing with no note", async () => {
    backend({ "GET /auth/state": () => json({ hasUsers: true, signedIn: false, brand: acme }) });
    renderApp("/sign-in");
    const stays = await screen.findByText("Stays signed in for 30 days on this device.");
    expect(stays.nextElementSibling).toBeNull();
  });

  it("shows the note on the sign-in screen only", async () => {
    backend({ "GET /auth/state": () => json({ hasUsers: true, signedIn: false, brand: { ...acme, signInNote: "Support: help" } }) });
    const reset = renderApp("/reset?token=t");
    expect(await screen.findByText("Acme")).toBeTruthy();
    expect(screen.getByLabelText("New password")).toBeTruthy();
    expect(screen.queryByText("Support: help")).toBeNull();
    reset.unmount();
    backend(
      {
        "GET /auth/state": () => json({ hasUsers: true, signedIn: false, brand: { ...acme, signInNote: "Support: help" } }),
        "GET /auth/invite": () => json({ siteName: "Acme site", roleName: "Editor", email: "new@example.com", locales: [] }),
      },
    );
    renderApp("/invite?token=t");
    await screen.findByLabelText("Your name");
    expect(screen.queryByText("Support: help")).toBeNull();
  });

  it("works when the state cannot be read", async () => {
    backend({ "GET /auth/state": () => problem(500, "boom") });
    renderApp("/reset?token=t");
    expect(await screen.findByLabelText("New password")).toBeTruthy();
    expect(screen.getByText("Openholm")).toBeTruthy();
  });
});
