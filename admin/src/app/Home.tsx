import { Inbox } from "lucide-react";
import { useEffect } from "react";
import { Navigate, useLocation, useNavigate } from "react-router";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { EmptyState } from "../ui";

// "/" opens the first screen the manifest grants on the current site.
export function Home() {
  const { manifest } = useShell();
  const location = useLocation();
  const navigate = useNavigate();
  const items = manifest.sections.flatMap((s) => s.items);
  const first = items[0];
  const hasState = location.state !== null && location.state !== undefined;

  // The site switcher and "Sign out" arrive here with a one-shot instruction in the location state. The
  // redirect below replaces this entry and so drops it; with no screen to go to, drop it here, so a reload
  // or Back/Forward never repeats the instruction.
  useEffect(() => {
    if (!first && hasState) void navigate(location.pathname + location.search, { replace: true, state: null });
  }, [first, hasState, location.pathname, location.search, navigate]);

  if (first) return <Navigate to={first.route} replace />;
  return <EmptyState icon={<Inbox size={24} />} title={t("shell.noItems.title")} description={t("shell.noItems.body")} />;
}
