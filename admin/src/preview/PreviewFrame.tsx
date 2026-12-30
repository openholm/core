import { ExternalLink, Link2, LoaderCircle } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, IconButton, InlineAlert } from "../ui";
import control from "../ui/control.module.css";
import { withTheme } from "./api";
import type { BlockAction } from "./bridge";
import { listen, send } from "./bridge";
import type { Device } from "./DeviceToggle";
import { DEVICE_WIDTH, DeviceToggle } from "./DeviceToggle";
import { useOpenInTab } from "./ShareDialog";
import { usePanelLink } from "./usePanelLink";
import styles from "./preview.module.css";

function originOf(url: string): string | null {
  try {
    return new URL(url).origin;
  } catch {
    return null;
  }
}

// Size of the box the page is shown in, for scaling it down to fit.
function useBoxSize() {
  const ref = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ width: 0, height: 0 });
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) => {
      if (entry) setSize({ width: entry.contentRect.width, height: entry.contentRect.height });
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  return { ref, ...size };
}

export interface PreviewFrameProps {
  type: string;
  entryId: string;
  // The draft's public address ("/uk/blog/hello"), shown with the site's host in the toolbar (as in the canvas meta
  // line).
  address: string;
  // Time of the last successful save: a new value reloads the page.
  savedAt: Date | null;
  // The block selected in the canvas; the page outlines it and tags it with the label.
  highlight: { block: string; label: string } | null;
  // A block clicked in the page, with the field of its data that was hit when the theme marks it.
  onSelect: (block: string, field?: string) => void;
  // A field of the entry itself clicked in the page.
  onField: (field: string) => void;
  // A button of the tag on the selected block; missing for a read-only user, whose tag then shows only the label.
  onAction?: (action: BlockAction, block: string) => void;
  // Full-width Preview mode (else the Split panel).
  full: boolean;
  onBack: () => void;
  // Missing without the right to make share links.
  onShare?: () => void;
  // On a phone: the page at the screen's own width, without the toolbar.
  phone?: boolean;
  // The theme of a theme test chosen to look at; null: the current one.
  theme: string | null;
  onTheme: (theme: string) => void;
}

type Phase = "loading" | "updating" | "ready";

// The entry's draft on the site host, framed.
export function PreviewFrame({
  type, entryId, address, savedAt, highlight, onSelect, onField, onAction, full, onBack, onShare,
  phone = false, theme, onTheme,
}: PreviewFrameProps) {
  const { site, manifest } = useShell();
  const { link, failed, retry, renewIfDue } = usePanelLink(site.id, type, entryId);
  const openInTab = useOpenInTab(type, entryId, theme);
  const [device, setDevice] = useState<Device>("desktop");
  const [phase, setPhase] = useState<Phase>("loading");
  // Blocks the page marked; null until it reports.
  const [marks, setMarks] = useState<number | null>(null);
  const frame = useRef<HTMLIFrameElement>(null);
  const box = useBoxSize();
  const scrollY = useRef(0);
  const highlightRef = useRef(highlight);
  highlightRef.current = highlight;
  const onSelectRef = useRef(onSelect);
  onSelectRef.current = onSelect;
  const onFieldRef = useRef(onField);
  onFieldRef.current = onField;
  const onActionRef = useRef(onAction);
  onActionRef.current = onAction;
  const phaseRef = useRef(phase);
  phaseRef.current = phase;
  const linkOrigin = link ? originOf(link.url) : null;
  // A page at the admin's own origin would be same-origin with the admin despite the sandbox: never framed.
  const sameOrigin = linkOrigin === window.location.origin;
  const origin = sameOrigin ? null : linkOrigin;

  // The admin's frame-src lists the sites' addresses from when it loaded: a site or address added since is refused
  // by the browser, which reports it here.
  const [blocked, setBlocked] = useState(false);
  useEffect(() => {
    if (!origin) return;
    setBlocked(false);
    function onViolation(e: Event) {
      const v = e as SecurityPolicyViolationEvent;
      const directive = v.effectiveDirective || v.violatedDirective || "";
      if ((directive.startsWith("frame-src") || directive.startsWith("child-src")) && originOf(v.blockedURI) === origin) setBlocked(true);
    }
    document.addEventListener("securitypolicyviolation", onViolation);
    return () => document.removeEventListener("securitypolicyviolation", onViolation);
  }, [origin]);

  useEffect(() => {
    const el = frame.current;
    if (!el || !origin) return;
    return listen(el, origin, {
      // A (re)loaded page gets its scroll position and the selected block back.
      onReady(n) {
        setMarks(n);
        setPhase("ready");
        if (scrollY.current > 0) send(el, origin, { kind: "openholm-scroll-to", y: scrollY.current });
        const lit = highlightRef.current;
        if (lit) send(el, origin, { kind: "openholm-highlight", ...lit, actions: onActionRef.current !== undefined });
      },
      // Only right after the user clicked into the page (the frame then has the focus): a page script posting
      // on its own cannot move the editor's focus or selection. Selecting moves the focus to the canvas.
      onSelect(block, field) {
        if (document.activeElement === el) onSelectRef.current(block, field);
      },
      onField(field) {
        if (document.activeElement === el) onFieldRef.current(field);
      },
      // The same rule for the tag's buttons, and only on the block the tag is on; a delete still asks in the admin.
      onAction(action, block) {
        const act = onActionRef.current;
        if (act && document.activeElement === el && block === highlightRef.current?.block) act(action, block);
      },
      onScroll(y) {
        scrollY.current = y;
      },
    });
  }, [origin]);

  const litBlock = highlight?.block;
  const litLabel = highlight?.label;
  const actions = onAction !== undefined;
  useEffect(() => {
    const el = frame.current;
    if (el && origin && litBlock !== undefined && litLabel !== undefined && phaseRef.current === "ready") {
      send(el, origin, { kind: "openholm-highlight", block: litBlock, label: litLabel, actions });
    }
  }, [litBlock, litLabel, actions, origin]);

  // A renewed token loads the page again.
  const shownUrl = useRef<string | null>(null);
  const url = link ? (theme === null ? link.url : withTheme(link.url, theme)) : null;
  useEffect(() => {
    if (url === null) return;
    if (shownUrl.current !== null && shownUrl.current !== url) setPhase("updating");
    shownUrl.current = url;
  }, [url]);

  // Every successful save reloads the page: with the same token, or with a new one when it is due.
  const seenSave = useRef(savedAt);
  useEffect(() => {
    if (savedAt === seenSave.current) return;
    seenSave.current = savedAt;
    const el = frame.current;
    if (!el || url === null) return;
    setPhase("updating");
    const renewing = renewIfDue();
    // Setting src again navigates the frame even when it is the same address.
    if (renewing) void renewing.then((renewed) => renewed || el.setAttribute("src", url));
    else el.setAttribute("src", url);
  }, [savedAt, url, renewIfDue]);

  const width = phone ? box.width || DEVICE_WIDTH.mobile : DEVICE_WIDTH[device];
  const scale = box.width > 0 ? Math.min(1, box.width / width) : 1;
  const status = phase === "loading" ? t("preview.loading") : phase === "updating" ? t("preview.updating") : "";

  // The site's host and the address, as the canvas meta line shows them; the token stays in the frame's src.
  const shown = `${site.host}${address}`;

  // Only a site with a theme test has more than one theme; the current one comes first.
  const themes = manifest.site.themes;
  const themeSelect = themes.length > 1 && (
    <select
      aria-label={t("preview.theme")}
      value={theme ?? themes[0]?.id}
      onChange={(e) => onTheme(e.target.value)}
      className={`${control.control} ${styles.theme}`}
    >
      {themes.map((th) => (
        <option key={th.id} value={th.id}>
          {th.name}
        </option>
      ))}
    </select>
  );

  return (
    <div className={styles.preview}>
      {!phone && (
        <div className={themeSelect ? `${styles.bar} ${styles.barWithTheme}` : styles.bar}>
          <DeviceToggle value={device} onChange={setDevice} />
          {themeSelect}
          <span className={styles.url}>{shown}</span>
          <span className={styles.caption}>{t("preview.draft")}</span>
          {full && marks !== 0 && <span className={styles.caption}>{t("preview.clickHint")}</span>}
          {onShare && (
            <Button size="sm" variant="ghost" className={styles.shareButton} icon={<Link2 size={16} aria-hidden="true" />} onClick={onShare}>
              {t("preview.share")}
            </Button>
          )}
          {onShare && <IconButton label={t("preview.openWindow")} icon={<ExternalLink size={16} />} className={styles.barIcon} onClick={() => void openInTab()} />}
          {full && (
            <Button size="sm" onClick={onBack}>
              {t("preview.back")}
            </Button>
          )}
        </div>
      )}
      {phone && themeSelect && <div className={styles.themeRow}>{themeSelect}</div>}
      <div className={`${styles.area} ${phone ? styles.areaPhone : ""}`}>
        {marks === 0 && (
          <p role="note" className={styles.note}>
            {t("preview.noSelect")}
          </p>
        )}
        {sameOrigin && <InlineAlert tone="error">{t("preview.sameOrigin")}</InlineAlert>}
        {blocked && (
          <InlineAlert tone="info" action={<Button size="sm" onClick={() => window.location.reload()}>{t("preview.reload")}</Button>}>
            {t("preview.reloadAdmin")}
          </InlineAlert>
        )}
        {failed && !link && (
          <InlineAlert tone="error" action={<Button size="sm" onClick={retry}>{t("common.retry")}</Button>}>
            {t("preview.failed")}
          </InlineAlert>
        )}
        <div ref={box.ref} className={styles.viewport}>
          {url !== null && origin && (
            <div className={styles.device} style={{ width: width * scale, height: box.height || undefined }}>
              {/* The page runs at the site origin, never the admin's, so scripts plus its own origin cannot reach the admin;
                  no top navigation, popups or forms. */}
              <iframe
                ref={frame}
                title={t("preview.frame")}
                src={url}
                sandbox="allow-scripts allow-same-origin"
                referrerPolicy="no-referrer"
                className={styles.frame}
                // Pages without the bridge (an error, the expired page) never report ready.
                onLoad={() => setPhase("ready")}
                style={{ width: `${width}px`, height: box.height ? `${box.height / scale}px` : "100%", transform: scale < 1 ? `scale(${scale})` : undefined }}
              />
            </div>
          )}
          <span role="status" className={link && status ? `${styles.status} ${phase === "loading" ? styles.loadingStatus : ""}` : styles.statusIdle}>
            {link && status && (
              <>
                <LoaderCircle size={12} className={styles.spin} aria-hidden="true" />
                {status}
              </>
            )}
          </span>
        </div>
      </div>
    </div>
  );
}
