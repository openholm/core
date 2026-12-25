import { act, renderHook } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Message } from "../inbox/api";
import { useNote } from "../inbox/useNote";
import { json, mockApi } from "../test/mockApi";
import { ToastProvider } from "../ui";
import { useAutosave } from "./useAutosave";

function setVisible(state: "visible" | "hidden") {
  Object.defineProperty(document, "visibilityState", { configurable: true, value: state });
  act(() => void document.dispatchEvent(new Event("visibilitychange")));
}

beforeEach(() => vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] }));
afterEach(() => {
  delete (document as { visibilityState?: unknown }).visibilityState;
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("leaving the page for another app", () => {
  it("sends a pending edit at once", async () => {
    const save = vi.fn(async () => {});
    const { result } = renderHook(() => useAutosave({ save }));
    act(() => result.current.touch());
    expect(save).not.toHaveBeenCalled();
    setVisible("hidden");
    await act(async () => {});
    expect(save).toHaveBeenCalledTimes(1);
    // The wait is over: nothing goes out twice.
    await act(async () => void vi.advanceTimersByTime(5000));
    expect(save).toHaveBeenCalledTimes(1);
  });

  it("sends nothing when nothing is pending, for a page not created yet, or on coming back", async () => {
    const save = vi.fn(async () => {});
    renderHook(() => useAutosave({ save }));
    setVisible("hidden");
    const fresh = renderHook(() => useAutosave({ save, auto: false }));
    act(() => fresh.result.current.touch());
    setVisible("hidden");
    setVisible("visible");
    await act(async () => {});
    expect(save).not.toHaveBeenCalled();
  });

  it("sends a pending note at once", async () => {
    const m = { id: 5, note: "", noteUpdatedAt: "", noteUpdatedBy: "", sender: "Mary" } as unknown as Message;
    const api = mockApi({ "PATCH /modules/forms/1/messages/5": () => json({ ...m, note: "Call" }) });
    const client = new QueryClient();
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>
        <ToastProvider>{children}</ToastProvider>
      </QueryClientProvider>
    );
    const { result } = renderHook(() => useNote(client, 1, m), { wrapper });
    act(() => result.current.change("Call"));
    setVisible("hidden");
    await act(async () => {});
    expect(api.bodies["PATCH /modules/forms/1/messages/5"]).toEqual([{ note: "Call" }]);
  });
});
