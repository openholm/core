import { FolderOpen } from "lucide-react";
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Navigate, Outlet, useLocation, useNavigate } from "react-router";
import { UNAUTHORIZED_EVENT } from "../api/client";
import { AuthLayout } from "../auth/AuthLayout";
import { UploadQueue } from "../media/UploadQueue";
import { NoUsers } from "../auth/NoUsers";
import { noBrand, useAuthState, useMe } from "../auth/useSession";
import { BrandMark } from "../brand/BrandMark";
import { brandLogos, storedSiteBrand, useSiteBrand } from "../brand/useSiteBrand";
import { t } from "../i18n/t";
import { Button, EmptyState, InlineAlert, Skeleton, ToastProvider, useToast } from "../ui";
import { rememberMainPath } from "./lastMainPath";
import { PanelSlotProvider, usePanelSlotState } from "./panelSlot";
import { BottomBar } from "./BottomBar";
import { PhoneFrameProvider } from "./phoneFrame";
import { activeRail, railSections, SETTINGS } from "./railModel";
import { Rail, RailLoading } from "./Rail";
import { SectionPanel } from "./SectionPanel";
import { SessionExpiredDialog } from "./SessionExpiredDialog";
import styles from "./Shell.module.css";
import { Sheet } from "../ui/Sheet";
import { useKeyboardInset, useViewportTop } from "../ui/useKeyboardInset";
import { usePhone } from "../ui/usePhone";
import { TopBar } from "./TopBar";
import { Palette } from "./palette/Palette";
import { Bell } from "./Bell";
import { useCounts } from "./useCounts";
import { LiveContext, useLiveRefresh } from "../live/useLive";
import { LanguageMenu } from "./LanguageMenu";
import { useWorkingLanguage } from "./workingLanguage";
import { useSites } from "../sites/api";
import { isEditorPath, useFold } from "./useFold";
import type { Me } from "./context";
import { ShellContext } from "./context";
import { useCurrentSite } from "./site";
import { useManifest } from "./useManifest";
import { DocTabs } from "./tabs/DocTabs";
import { useDocTabs } from "./tabs/useDocTabs";
import { TabUnsavedContext } from "./tabs/unsaved";

// Layout route of every signed-in screen. It decides from /auth/state what to show:
// the first-run notice, the sign-in redirect, or the frame around the page.
export function Shell() {
  const state = useAuthState();
  const location = useLocation();

  if (state.isPending) {
    return (
      <AuthLayout>
        <Skeleton height={20} width="40%" />
        <Skeleton height={36} />
      </AuthLayout>
    );
  }
  if (state.isError) {
    return (
      <AuthLayout>
        <InlineAlert tone="error" action={<Button size="sm" onClick={() => void state.refetch()}>{t("common.retry")}</Button>}>
          {t("auth.unreachable")}
        </InlineAlert>
      </AuthLayout>
    );
  }
  if (!state.data.hasUsers) return <NoUsers />;
  if (!state.data.signedIn) {
    return <Navigate to="/sign-in" replace state={{ from: location.pathname + location.search }} />;
  }
  return (
    <ToastProvider>
      <SignedIn />
    </ToastProvider>
  );
}

function SignedIn() {
  const me = useMe();
  const [expired, setExpired] = useState(false);
  const inst = useAuthState().data?.brand ?? noBrand;
  // Before the site is known the frame wears the logos kept from the last load, if they are the site's to show.
  const logos = brandLogos(inst, storedSiteBrand(useLocation().pathname));

  // A 401 outside /auth/* means the session ended while the page was open; sign in again in place.
  useEffect(() => {
    const open = () => setExpired(true);
    window.addEventListener(UNAUTHORIZED_EVENT, open);
    return () => window.removeEventListener(UNAUTHORIZED_EVENT, open);
  }, []);

  // A file dropped just beside a drop target (a field card, the gallery, the cover) would be opened by the browser in
  // this tab and leave the admin: a file drag no target took is refused. File inputs keep their own drop.
  useEffect(() => {
    const guard = (e: DragEvent) => {
      if (e.defaultPrevented || !e.dataTransfer?.types.includes("Files")) return;
      if (e.target instanceof HTMLInputElement && e.target.type === "file") return;
      e.preventDefault();
      if (e.type === "dragover") e.dataTransfer.dropEffect = "none";
    };
    window.addEventListener("dragover", guard);
    window.addEventListener("drop", guard);
    return () => {
      window.removeEventListener("dragover", guard);
      window.removeEventListener("drop", guard);
    };
  }, []);

  return (
    <>
      {me.data ? (
        <Frame me={me.data} />
      ) : (
        <div className={styles.frame}>
          <header className={styles.topbar}>
            <div className={styles.brand}>
              {logos.logo || logos.logoDark ? (
                <BrandMark size={26} name={inst.name} logo={logos.logo} logoDark={logos.logoDark} logoHasName={logos.logoHasName} />
              ) : (
                inst.name || t("brand.name")
              )}
            </div>
          </header>
          <div className={styles.body}>
            <RailLoading />
            <main className={styles.content}>
              {me.isError ? (
                <InlineAlert tone="error" action={<Button size="sm" onClick={() => void me.refetch()}>{t("common.retry")}</Button>}>
                  {t("shell.loadFailed")}
                </InlineAlert>
              ) : (
                <Loading />
              )}
            </main>
          </div>
        </div>
      )}
      <SessionExpiredDialog open={expired} onClose={() => setExpired(false)} />
    </>
  );
}

function Loading() {
  return (
    <div role="status" aria-label={t("ui.loading")} className={styles.loading}>
      <Skeleton height={28} width="30%" />
      <Skeleton height={16} />
      <Skeleton height={16} width="80%" />
    </div>
  );
}

function Frame({ me }: { me: Me }) {
  const { site, setSite, refused } = useCurrentSite(me.sites);
  const toast = useToast();
  const told = useRef(false);
  const siteName = site?.name;

  // An entry link to a site this user has no role on opened another one: say so, once.
  useEffect(() => {
    if (refused === undefined || siteName === undefined || told.current) return;
    told.current = true;
    toast.push({ message: t("shell.siteRefused", { site: siteName }) });
  }, [refused, siteName, toast]);
  const manifest = useManifest(site?.id);
  const location = useLocation();
  const siteBrand = useSiteBrand(site?.id, manifest.data, location.pathname);
  const navigate = useNavigate();
  // The ?m= of a refused entry names a message of another site: the screen waits until the address drops it with the
  // entry's ?site= (a data router navigates asynchronously, so the screen could read it first). Only while ?site= is
  // there: a message opened later on the site that did open carries ?m= too.
  const entry = new URLSearchParams(location.search);
  const dropping = refused !== undefined && entry.has("site") && entry.has("m");
  const outletShown = site !== undefined && manifest.data !== undefined && !dropping;
  const hasState = location.state !== null && location.state !== undefined;

  // The site's languages come with the sites list, which everybody may read (the Languages screen needs settings).
  const sites = useSites();
  const defaultLocale = manifest.data?.site.defaultLocale ?? "";
  // Unreadable languages: work in the default one rather than ask the lists for a language that may be gone.
  const locales = sites.isError ? [defaultLocale] : sites.data?.find((s) => s.id === site?.id)?.locales.map((l) => l.code);
  const [lang, setLang] = useWorkingLanguage(site?.id ?? 0, locales, defaultLocale);

  // The ⌘K palette; focus goes back where it was when it closes.
  const [palette, setPalette] = useState(false);
  const before = useRef<HTMLElement | null>(null);
  const openPalette = useCallback(() => {
    before.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    setPalette(true);
  }, []);
  const closePalette = useCallback(() => {
    setPalette(false);
    before.current?.focus();
  }, []);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      // e.code too: on a Cyrillic layout e.key is "л".
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && (e.key.toLowerCase() === "k" || e.code === "KeyK")) {
        e.preventDefault();
        openPalette();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [openPalette]);

  const live = useLiveRefresh(site && manifest.data ? site.id : undefined);
  const counts = useCounts(site && manifest.data ? site.id : undefined, live.connected);
  // Whatever reads the manifest again after an action (a schedule, a bulk run, the trash, the Inbox) refreshes the
  // bell too; the first read needs nothing.
  const manifestAt = manifest.dataUpdatedAt;
  const refetchCounts = counts.refetch;
  const seenManifest = useRef(0);
  useEffect(() => {
    if (manifestAt === 0) return;
    if (seenManifest.current !== 0 && seenManifest.current !== manifestAt) void refetchCounts();
    seenManifest.current = manifestAt;
  }, [manifestAt, refetchCounts]);
  const inboxUnread = counts.data?.inboxUnread ?? 0;
  const scheduledFailed = counts.data?.scheduledFailed ?? 0;

  const slot = usePanelSlotState();
  const fold = useFold(location.pathname);
  const sections = manifest.data?.sections;
  const entries = sections ? railSections(sections) : [];
  const active = sections ? activeRail(location.pathname, sections) : undefined;
  const railEntry = entries.find((e) => e.id === active);
  // Content and settings always have a panel; another section only with more than one item or a screen filling it.
  const phone = usePhone();
  const panelShown =
    !phone && !fold.folded && railEntry !== undefined && (railEntry.id === "content" || railEntry.id === SETTINGS || railEntry.items.length > 1 || slot.filled);

  // Remember where the person was so Back in settings mode can return there; never a settings path.
  useEffect(() => {
    if (sections !== undefined && active !== SETTINGS) rememberMainPath(location.pathname + location.search);
  }, [sections, active, location.pathname, location.search]);

  // ⌘\ (Ctrl+\) folds and unfolds the section panel.
  const toggleFold = fold.toggle;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && (e.key === "\\" || e.code === "Backslash")) {
        e.preventDefault();
        toggleFold();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [toggleFold]);

  // The site switcher and "Sign out" navigate to "/" with a one-shot instruction in the location state; the
  // header and useCurrentSite have read it in this commit. Normally the start page (Home) consumes it. Without
  // an outlet (no site, manifest loading or failed) Home is not there, so drop it here: a reload or
  // Back/Forward must not repeat the instruction. Home is unmounted then, so the two cannot race.
  useEffect(() => {
    if (!outletShown && hasState) void navigate(location.pathname + location.search, { replace: true, state: null });
  }, [outletShown, hasState, location.pathname, location.search, navigate]);

  // The document tabs bar: only on document screens, once the screen itself shows.
  const tabs = useDocTabs({ userId: me.id, siteId: site?.id, manifest: manifest.data });
  const tabsShown = !phone && outletShown && isEditorPath(location.pathname) && tabs.screen !== null;

  // A phone: the sections open as a sheet, by the rail entry's id; any navigation closes it.
  const [sheet, setSheet] = useState<string | null>(null);
  const sheetEntry = phone ? entries.find((e) => e.id === sheet) : undefined;
  useEffect(() => setSheet(null), [location.key]);
  // Screens that take the whole phone (an open message) hide the bars; a document always does.
  const [hiding, setHiding] = useState(0);
  const hide = useCallback(() => {
    setHiding((n) => n + 1);
    return () => setHiding((n) => n - 1);
  }, []);
  const barsShown = !phone || (hiding === 0 && !isEditorPath(location.pathname));
  const keyboard = useKeyboardInset();
  const viewportTop = useViewportTop();
  const bottomBar = phone && barsShown && keyboard === 0 && sections !== undefined;
  useLayoutEffect(() => {
    const root = document.documentElement.style;
    root.setProperty("--openholm-keyboard", `${phone ? keyboard : 0}px`);
    root.setProperty("--openholm-viewport-top", `${phone ? viewportTop : 0}px`);
    root.setProperty("--openholm-bottom-bar", bottomBar ? "calc(62px + env(safe-area-inset-bottom, 0px))" : "0px");
    return () => {
      root.removeProperty("--openholm-keyboard");
      root.removeProperty("--openholm-viewport-top");
      root.removeProperty("--openholm-bottom-bar");
    };
  }, [phone, keyboard, viewportTop, bottomBar]);
  // Under the notch in phone mode only, where the frame leaves room for it: a phone held sideways has the desktop's frame,
  // which the browser itself keeps clear of the notch.
  useLayoutEffect(() => {
    const meta = document.querySelector<HTMLMetaElement>('meta[name="viewport"]');
    if (!phone || !meta) return;
    const plain = meta.content;
    meta.content = `${plain}, viewport-fit=cover`;
    return () => {
      meta.content = plain;
    };
  }, [phone]);
  const language = manifest.data && locales && locales.length > 1 && <LanguageMenu lang={lang} locales={locales} defaultLocale={defaultLocale} onPick={setLang} />;
  const phoneFrame = useMemo(
    () => ({ phone, hide, openSections: () => setSheet(active ?? null), language: phone ? language : null }),
    // The switcher is made of these.
    [phone, hide, active, lang, locales?.join(" "), defaultLocale, setLang],
  );

  let content;
  if (!site) {
    content = <EmptyState icon={<FolderOpen size={24} />} title={t("shell.noSites.title")} description={t("shell.noSites.body")} />;
  } else if (manifest.data && !dropping) {
    content = (
      <ShellContext value={{ me, site, manifest: manifest.data, setSite, lang, setLang, locales }}>
        <PanelSlotProvider value={slot.value}>
          <PhoneFrameProvider value={phoneFrame}>
            <Outlet />
          </PhoneFrameProvider>
        </PanelSlotProvider>
      </ShellContext>
    );
  } else if (manifest.isError) {
    content = (
      <InlineAlert tone="error" action={<Button size="sm" onClick={() => void manifest.refetch()}>{t("common.retry")}</Button>}>
        {t("shell.loadFailed")}
      </InlineAlert>
    );
  } else {
    content = <Loading />;
  }

  return (
    <div className={styles.frame}>
      {barsShown && (
        <TopBar
          me={me}
          site={site}
          siteBrand={siteBrand}
          onSearch={site && manifest.data ? openPalette : undefined}
          phone={phone}
          language={phone ? undefined : language}
          bell={site && manifest.data && <Bell site={site.id} inboxUnread={inboxUnread} scheduledFailed={scheduledFailed} />}
        />
      )}
      <div className={styles.body}>
        {phone ? null : sections ? <Rail entries={entries} active={active} counts={{ messages: inboxUnread }} onActiveClick={fold.narrow || (fold.folded && !isEditorPath(location.pathname)) ? fold.toggle : undefined} /> : <RailLoading />}
        {panelShown && railEntry && manifest.data && (
          <SectionPanel manifest={manifest.data} entry={railEntry} siteName={siteName ?? ""} slotRef={slot.setEl} overlay={fold.overlay} site={site?.id} lang={lang} />
        )}
        <main className={`${styles.content} ${tabsShown ? styles.withTabs : ""}`}>
          {tabsShown && tabs.screen && (
            <DocTabs
              tabs={tabs.state.tabs}
              siteId={site!.id}
              active={tabs.route ? `${tabs.route.type}:${tabs.route.id}` : null}
              screen={tabs.screen}
              multiLang={(locales?.length ?? 0) > 1}
              unsaved={tabs.unsaved}
              onSelect={tabs.select}
              onSelectScreen={tabs.selectScreen}
              onClose={tabs.close}
              onCloseOthers={tabs.closeOthers}
            />
          )}
          <LiveContext value={live}>
            <TabUnsavedContext value={tabs.setUnsaved}>{content}</TabUnsavedContext>
          </LiveContext>
        </main>
      </div>
      {bottomBar && <BottomBar entries={entries} active={active} counts={{ messages: inboxUnread }} onSections={setSheet} />}
      {sheetEntry && manifest.data && (
        <Sheet label={t("nav.panel", { section: sheetEntry.settings ? t("nav.settings") : sheetEntry.label })} onClose={() => setSheet(null)}>
          {/* The item of the screen already open navigates nowhere new, but closes the sheet all the same. */}
          <div onClick={(e) => (e.target as Element).closest("a") && setSheet(null)}>
            <SectionPanel
              manifest={manifest.data}
              entry={sheetEntry}
              siteName={siteName ?? ""}
              slotRef={sheetEntry.id === active ? slot.setEl : undefined}
              overlay={false}
              phone
              filled={sheetEntry.id === active && slot.filled}
              site={site?.id}
              lang={lang}
            />
          </div>
        </Sheet>
      )}
      {palette && site && manifest.data && (
        <Palette onClose={closePalette} me={me} site={site} manifest={manifest.data} lang={lang} locales={locales ?? [defaultLocale]} setLang={setLang} />
      )}
      {/* Uploads go on while the screens change. */}
      {/* In a document on a phone the field and its card show the progress; the dock would cover the text. */}
      {barsShown && <UploadQueue />}
    </div>
  );
}
