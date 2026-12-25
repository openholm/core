// The Vitest setup of a module's admin tests (the SDK preset names it): Testing Library cleans up after each test.
import { cleanup } from "@testing-library/react";
import { afterEach, vi } from "vitest";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
