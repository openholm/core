import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { ShellValue } from "../shell/context";
import { ShellContext } from "../shell/context";
import { manifestOf, meOf, siteA, siteB } from "../test/fixtures";
import { Gated } from "./Gated";

type Site = typeof siteA | typeof siteB;

// A shell of the site whose menu has the items given.
function shellOf(site: Site, items: string[]): ShellValue {
  const manifest = manifestOf(site.id);
  manifest.sections[0]!.items = items.map((id) => ({ id, label: id, route: `/${id}` }));
  return { me: meOf([siteA, siteB]), site, manifest, setSite: () => {} } as unknown as ShellValue;
}

function tree(site: Site, items: string[]) {
  return (
    <ShellContext value={shellOf(site, items)}>
      <Gated item="trash" sticky>
        <p>The trash screen</p>
      </Gated>
    </ShellContext>
  );
}

describe("Gated", () => {
  it("keeps a sticky screen after its item left the menu", () => {
    const { rerender } = render(tree(siteA, ["trash"]));
    expect(screen.getByText("The trash screen")).toBeTruthy();
    rerender(tree(siteA, []));
    expect(screen.getByText("The trash screen")).toBeTruthy();
  });

  it("does not carry a sticky screen over to another site", () => {
    const { rerender } = render(tree(siteA, ["trash"]));
    expect(screen.getByText("The trash screen")).toBeTruthy();
    rerender(tree(siteB, []));
    expect(screen.queryByText("The trash screen")).toBeNull();
    expect(screen.getByText("Page not found")).toBeTruthy();
  });
});
