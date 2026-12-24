import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { BrandMark } from "./BrandMark";

function mark(props: Partial<React.ComponentProps<typeof BrandMark>> = {}) {
  return render(
    <span data-testid="slot">
      <BrandMark size={26} name="" logoHasName={false} uppercase {...props} />
    </span>,
  );
}

describe("BrandMark", () => {
  it("with no brand keeps today's square with the O and the upper-case product name", () => {
    mark();
    const slot = screen.getByTestId("slot");
    expect(slot.textContent).toBe("OOPENHOLM");
    expect(slot.querySelector("img")).toBeNull();
    // The name stays a bare text node beside the square, as before.
    expect(slot.childNodes).toHaveLength(2);
    expect(slot.firstElementChild?.getAttribute("aria-hidden")).toBe("true");
  });

  it("with only a name shows its first letter in the square and the name", () => {
    mark({ name: "acme" });
    const slot = screen.getByTestId("slot");
    expect(slot.querySelector("[aria-hidden]")?.textContent).toBe("A");
    expect(slot.textContent).toBe("AACME");
  });

  it("keeps the case of the name when not asked for upper case", () => {
    mark({ name: "Acme", uppercase: false, size: 36 });
    expect(screen.getByTestId("slot").textContent).toBe("AAcme");
  });

  it("shows a logo in place of the square; the name text beside it names it, so the image has no alt", () => {
    mark({ name: "Acme", logo: "/api/brand/logo?v=1" });
    const slot = screen.getByTestId("slot");
    const img = slot.querySelector("img")!;
    expect(img.getAttribute("src")).toBe("/api/brand/logo?v=1");
    expect(img.getAttribute("alt")).toBe("");
    expect(screen.queryByRole("img")).toBeNull();
    expect(slot.querySelector("[aria-hidden]")).toBeNull();
    expect(slot.textContent).toBe("ACME");
  });

  it("falls back to Openholm for the alt text when the logo shows the name", () => {
    mark({ logo: "/l.png", logoHasName: true });
    expect(screen.getByRole("img", { name: "Openholm" })).toBeTruthy();
  });

  it("sizes the image by the slot", () => {
    mark({ logo: "/l.png", size: 36 });
    const img = screen.getByTestId("slot").querySelector("img")!;
    expect(img.style.height).toBe("36px");
    expect(img.style.maxWidth).toBe("144px");
  });

  it("leaves the name text out when the logo already shows it", () => {
    mark({ name: "Acme", logo: "/l.png", logoHasName: true });
    expect(screen.getByTestId("slot").textContent).toBe("");
    expect(screen.getByRole("img", { name: "Acme" })).toBeTruthy();
  });

  it("keeps the name text when logoHasName is set but there is no logo", () => {
    mark({ name: "Acme", logoHasName: true });
    expect(screen.getByTestId("slot").textContent).toBe("AACME");
  });

  it("renders both logos for the CSS to pick by theme", () => {
    mark({ logo: "/light.png", logoDark: "/dark.png" });
    const imgs = Array.from(screen.getByTestId("slot").querySelectorAll("img"));
    expect(imgs.map((i) => i.getAttribute("src"))).toEqual(["/light.png", "/dark.png"]);
    expect(imgs[0]!.className).toContain("light");
    expect(imgs[1]!.className).toContain("dark");
  });

  it("uses the dark logo alone when there is no light one", () => {
    mark({ logoDark: "/dark.png" });
    const imgs = Array.from(screen.getByTestId("slot").querySelectorAll("img"));
    expect(imgs).toHaveLength(1);
    expect(imgs[0]!.getAttribute("src")).toBe("/dark.png");
  });

  it("takes the first character of a name, not half of a surrogate pair", () => {
    mark({ name: "😀 Club" });
    expect(screen.getByTestId("slot").querySelector("[aria-hidden]")?.textContent).toBe("😀");
  });

  it("can leave the name text to the caller", () => {
    mark({ name: "Acme", showName: false });
    expect(screen.getByTestId("slot").textContent).toBe("A");
  });
});
