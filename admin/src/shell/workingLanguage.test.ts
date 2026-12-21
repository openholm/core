import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import { pickLanguage, useWorkingLanguage } from "./workingLanguage";

beforeEach(() => localStorage.clear());

describe("working content language", () => {
  it("starts at the default", () => {
    const { result } = renderHook(() => useWorkingLanguage(1, ["en", "uk"], "en"));
    expect(result.current[0]).toBe("en");
  });

  it("remembers per site", () => {
    const { result } = renderHook(() => useWorkingLanguage(1, ["en", "uk"], "en"));
    act(() => result.current[1]("uk"));
    expect(result.current[0]).toBe("uk");
    expect(localStorage.getItem("openholm.lang.1")).toBe("uk");
    const other = renderHook(() => useWorkingLanguage(2, ["en", "uk"], "en"));
    expect(other.result.current[0]).toBe("en");
  });

  it("falls back when language is gone", () => {
    localStorage.setItem("openholm.lang.1", "de");
    const { result } = renderHook(() => useWorkingLanguage(1, ["en", "uk"], "en"));
    expect(result.current[0]).toBe("en");
  });

  it("keeps the stored one while the languages load", () => {
    expect(pickLanguage("uk", undefined, "en")).toBe("uk");
    expect(pickLanguage(null, undefined, "en")).toBe("en");
    expect(pickLanguage("uk", ["en", "uk"], "en")).toBe("uk");
  });
});
