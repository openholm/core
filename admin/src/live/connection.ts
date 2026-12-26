// What the server says changed (openholm.com/core/live): names only, the data is read again over the API.
export interface Signal {
  // content.*, schedules.changed, forms.*, jobs.changed, or resync: read everything on screen again.
  name: string;
  type?: string;
  doc?: string;
  entry?: string;
  locale?: string;
  // The entry's version after the change; missing when a module made it.
  version?: string;
}

export const RESYNC = "resync";

const RETRY_MIN = 2000;
const RETRY_MAX = 30_000;
// The server beats every 25 s; this long without a word and the connection is dead, whatever the browser thinks.
const SILENCE = 60_000;
const WATCH = 10_000;
// A first open slower than this may have missed a change since the screen read its data.
const SLOW = 2000;

interface Listener {
  signal: (s: Signal) => void;
  state: (connected: boolean) => void;
}

// Holds the site's stream while the tab is visible: a hidden tab gives its connection back (without HTTP/2 a browser
// has about six per host for all its tabs) and reads again when it is shown. Breaks are mended after 2 s, 4 s, ... 30 s.
// Every new stream but a quick first one begins with a resync, for what was missed. Returns the way to stop.
export function connect(site: number, on: Listener): () => void {
  if (typeof EventSource === "undefined") return () => undefined;
  let source: EventSource | null = null;
  let retry: ReturnType<typeof setTimeout> | null = null;
  let watch: ReturnType<typeof setInterval> | null = null;
  let tries = 0;
  let connected = false;
  let heard = 0;
  // Changes may have been missed since the last resync.
  let missed = false;
  // The tab was just shown: when the server is away its data is read all the same, once.
  let shown = false;

  function setConnected(next: boolean) {
    if (connected === next) return;
    connected = next;
    on.state(next);
  }

  function close() {
    source?.close();
    source = null;
    if (retry !== null) clearTimeout(retry);
    if (watch !== null) clearInterval(watch);
    retry = watch = null;
    setConnected(false);
  }

  function broken() {
    close();
    missed = true;
    if (shown) {
      shown = false;
      on.signal({ name: RESYNC });
    }
    const wait = Math.min(RETRY_MIN * 2 ** tries, RETRY_MAX) * (0.8 + 0.4 * Math.random());
    tries++;
    retry = setTimeout(open, wait);
  }

  function open() {
    if (document.visibilityState === "hidden") return;
    const started = Date.now();
    heard = started;
    const es = new EventSource(`/api/v1/sites/${site}/events`);
    source = es;
    es.onopen = () => {
      heard = Date.now();
      tries = 0;
      shown = false;
      setConnected(true);
      if (missed || heard - started > SLOW) on.signal({ name: RESYNC });
      missed = false;
    };
    es.onmessage = (e) => {
      heard = Date.now();
      const signal = parse(e.data);
      if (signal) on.signal(signal);
    };
    es.addEventListener("beat", () => (heard = Date.now()));
    es.onerror = broken;
    watch = setInterval(() => {
      if (Date.now() - heard > SILENCE) again();
    }, WATCH);
  }

  // A new stream now.
  function again() {
    close();
    missed = true;
    tries = 0;
    open();
  }

  function onVisibility() {
    if (document.visibilityState === "hidden") {
      close();
      return;
    }
    if (source) return;
    shown = true;
    again();
  }

  document.addEventListener("visibilitychange", onVisibility);
  open();
  return () => {
    document.removeEventListener("visibilitychange", onVisibility);
    close();
  };
}

function parse(data: string): Signal | null {
  try {
    const s = JSON.parse(data) as Signal | null;
    return typeof s?.name === "string" ? s : null;
  } catch {
    return null;
  }
}
