import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { FakeEventSource, setVisible, stubEventSource } from "../test/fakeEventSource";
import type { Signal } from "./connection";
import { connect } from "./connection";

let names: string[];
let states: boolean[];
let stop: () => void;

function start(site = 1) {
  stop = connect(site, { signal: (s: Signal) => names.push(s.name), state: (c) => states.push(c) });
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.spyOn(Math, "random").mockReturnValue(0.5); // no spread
  names = [];
  states = [];
  stubEventSource();
  setVisible(true);
});

afterEach(() => {
  stop();
  setVisible(true);
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("connect", () => {
  it("opens the site's stream and passes its signals on", () => {
    start();
    expect(FakeEventSource.all.map((s) => s.url)).toEqual(["/api/v1/sites/1/events"]);
    FakeEventSource.last.open();
    FakeEventSource.last.send({ name: "content.saved", type: "pages", entry: "e1" });
    expect(states).toEqual([true]);
    expect(names).toEqual(["content.saved"]);
  });

  it("a slow first open reads again, a quick one does not", () => {
    start();
    vi.advanceTimersByTime(2500);
    FakeEventSource.last.open();
    expect(names).toEqual(["resync"]);
  });

  it("a hidden tab holds no stream; coming back opens one and reads once", () => {
    start();
    FakeEventSource.last.open();
    setVisible(false);
    expect(FakeEventSource.live()).toHaveLength(0);
    vi.advanceTimersByTime(10 * 60_000);
    expect(FakeEventSource.all).toHaveLength(1);
    setVisible(true);
    expect(FakeEventSource.live()).toHaveLength(1);
    expect(names).toEqual([]);
    FakeEventSource.last.open();
    expect(names).toEqual(["resync"]);
    expect(states).toEqual([true, false, true]);
  });

  it("coming back while the server is away reads once all the same", () => {
    start();
    FakeEventSource.last.open();
    setVisible(false);
    setVisible(true);
    FakeEventSource.last.fail();
    expect(names).toEqual(["resync"]);
    vi.advanceTimersByTime(2000);
    FakeEventSource.last.fail();
    expect(names).toEqual(["resync"]);
  });

  it("starts in a hidden tab once it is shown", () => {
    setVisible(false);
    start();
    expect(FakeEventSource.all).toHaveLength(0);
    setVisible(true);
    expect(FakeEventSource.all).toHaveLength(1);
  });

  it("reconnects after 2, 4, 8, 16, 30, 30 s and reads again once open", () => {
    start();
    FakeEventSource.last.open();
    for (const [i, wait] of [2000, 4000, 8000, 16_000, 30_000, 30_000].entries()) {
      FakeEventSource.last.fail();
      expect(FakeEventSource.live()).toHaveLength(0);
      vi.advanceTimersByTime(wait - 1);
      expect(FakeEventSource.all).toHaveLength(i + 1);
      vi.advanceTimersByTime(1);
      expect(FakeEventSource.all).toHaveLength(i + 2);
    }
    expect(names).toEqual([]);
    FakeEventSource.last.open();
    expect(names).toEqual(["resync"]);
    // The next break starts over.
    FakeEventSource.last.fail();
    vi.advanceTimersByTime(2000);
    expect(FakeEventSource.live()).toHaveLength(1);
  });

  it("spreads the reconnects by a fifth", () => {
    vi.mocked(Math.random).mockReturnValue(1);
    start();
    FakeEventSource.last.fail();
    vi.advanceTimersByTime(2399);
    expect(FakeEventSource.all).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(FakeEventSource.all).toHaveLength(2);
  });

  it("beats keep the stream; an hour of sleep makes a new one and one read", () => {
    start();
    FakeEventSource.last.open();
    for (let i = 0; i < 8; i++) {
      vi.advanceTimersByTime(25_000);
      FakeEventSource.last.beat();
    }
    expect(FakeEventSource.all).toHaveLength(1);
    // Asleep: the clock goes on, no timer runs, nothing breaks the connection.
    vi.setSystemTime(Date.now() + 3_600_000);
    vi.advanceTimersByTime(20_000);
    expect(FakeEventSource.all).toHaveLength(2);
    FakeEventSource.last.open();
    expect(names).toEqual(["resync"]);
  });

  it("a stopped connection stays closed", () => {
    start();
    FakeEventSource.last.fail();
    stop();
    vi.advanceTimersByTime(60_000);
    setVisible(false);
    setVisible(true);
    expect(FakeEventSource.live()).toHaveLength(0);
  });

  it("a browser without EventSource is never connected", () => {
    vi.unstubAllGlobals();
    start();
    expect(states).toEqual([]);
  });

  it("drops a message it cannot read", () => {
    start();
    FakeEventSource.last.open();
    FakeEventSource.last.onmessage?.({ data: "{" });
    FakeEventSource.last.send({});
    expect(names).toEqual([]);
  });
});
