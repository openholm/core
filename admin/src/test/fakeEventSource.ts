import { act } from "@testing-library/react";
import { vi } from "vitest";

// EventSource as live/connection.ts uses it: the test opens it, sends its messages and breaks it.
export class FakeEventSource {
  static all: FakeEventSource[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((e: { data: string }) => void) | null = null;
  onerror: (() => void) | null = null;
  closed = false;
  private beats: (() => void)[] = [];
  constructor(readonly url: string) {
    FakeEventSource.all.push(this);
  }
  addEventListener(name: string, f: () => void) {
    if (name === "beat") this.beats.push(f);
  }
  close() {
    this.closed = true;
  }
  open() {
    act(() => this.onopen?.());
  }
  send(signal: Record<string, unknown>) {
    act(() => this.onmessage?.({ data: JSON.stringify(signal) }));
  }
  beat() {
    act(() => this.beats.forEach((f) => f()));
  }
  fail() {
    act(() => this.onerror?.());
  }
  static get last(): FakeEventSource {
    return FakeEventSource.all[FakeEventSource.all.length - 1]!;
  }
  static live(): FakeEventSource[] {
    return FakeEventSource.all.filter((s) => !s.closed);
  }
}

export function stubEventSource() {
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
}

// The tab goes to the back or comes to the front.
export function setVisible(visible: boolean) {
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => (visible ? "visible" : "hidden") });
  act(() => void document.dispatchEvent(new Event("visibilitychange")));
}
