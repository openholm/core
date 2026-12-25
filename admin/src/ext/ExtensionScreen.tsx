import { useLocation } from "react-router";
import { t } from "../i18n/t";
import { NotFound } from "../shell/Placeholders";
import { useShell } from "../shell/context";
import { Button, InlineAlert, Skeleton } from "../ui";
import { Boundary } from "./Boundary";
import type { ExtensionFiles } from "./loader";
import { useExtension } from "./loader";

interface Target {
  module: string;
  screen: string;
  route: string;
  files: ExtensionFiles;
}

// The menu item a path under /x/ belongs to: the one with a screen whose route is the longest prefix of the path. It
// is in the manifest only when the person may open it and its module is on, as with every menu item.
function targetOf(pathname: string, manifest: ReturnType<typeof useShell>["manifest"]): Target | null {
  let best: { route: string; screen: string } | null = null;
  for (const s of manifest.sections) {
    for (const it of s.items) {
      if (!it.screen) continue;
      if (pathname !== it.route && !pathname.startsWith(`${it.route}/`)) continue;
      if (!best || it.route.length > best.route.length) best = { route: it.route, screen: it.screen };
    }
  }
  if (!best) return null;
  const module = best.route.split("/")[2] ?? "";
  const files = manifest.extensions?.[module];
  return files ? { module, screen: best.screen, route: best.route, files } : null;
}

// /x/<module>/…: a screen of a module's admin extension.
export function ExtensionScreen() {
  const { manifest } = useShell();
  const { pathname } = useLocation();
  const target = targetOf(pathname, manifest);
  if (!target) return <NotFound />;
  return (
    <Boundary key={target.route} fallback={() => <Failed module={target.module} />}>
      <Screen target={target} path={pathname.slice(target.route.length)} />
    </Boundary>
  );
}

function Screen({ target, path }: { target: Target; path: string }) {
  const { def, error } = useExtension(target.module, target.files);
  if (error) throw error;
  if (!def) return <ScreenSkeleton />;
  const Shown = def.screens?.[target.screen];
  if (!Shown) throw new Error(`module "${target.module}": the admin extension has no screen "${target.screen}"`);
  return <Shown path={path} />;
}

function ScreenSkeleton() {
  return (
    <div role="status" aria-label={t("ui.loading")}>
      <Skeleton height={28} width="30%" />
      <Skeleton height={16} />
      <Skeleton height={16} width="80%" />
    </div>
  );
}

function Failed({ module }: { module: string }) {
  return (
    <InlineAlert
      tone="error"
      action={
        <Button size="sm" onClick={() => window.location.reload()}>
          {t("ext.reload")}
        </Button>
      }
    >
      <strong>{t("ext.failed")}</strong> {t("ext.failedBody", { module })}
    </InlineAlert>
  );
}
