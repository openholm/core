import { useQueryClient } from "@tanstack/react-query";
import { LogOut, UserRound } from "lucide-react";
import { useEffect } from "react";
import { useLocation, useNavigate } from "react-router";
import { api } from "../api/client";
import { expectOk } from "../api/errors";
import { setSignedIn } from "../auth/useSession";
import { t } from "../i18n/t";
import { Avatar, Menu, useToast } from "../ui";
import { useThemeMenuItems } from "./ThemeToggle";
import type { Me } from "./context";

export function AccountMenu({ me }: { me: Me }) {
  const navigate = useNavigate();
  const client = useQueryClient();
  const toast = useToast();
  const themeItems = useThemeMenuItems();
  const location = useLocation();
  const signOutRequested = (location.state as { signOut?: unknown } | null)?.signOut === true;

  async function signOut() {
    try {
      expectOk(await api.POST("/auth/sign-out"));
    } catch {
      toast.push({ tone: "error", message: t("account.signOutFailed") });
      return;
    }
    // The shell sees the signed-out state and leaves; sign-in drops what was cached.
    await setSignedIn(client, false);
    navigate("/sign-in", { replace: true });
  }

  // "Sign out" first navigates away (a screen with unsaved changes may block that and ask), and the
  // request is made only once the navigation went through; the session is never ended behind a prompt.
  useEffect(() => {
    if (signOutRequested) void signOut();
    // Once per navigation, which gets its own key.
  }, [signOutRequested, location.key]);

  return (
    <Menu
      label={t("account.menu")}
      trigger={<Avatar name={me.name} size="sm" />}
      items={[
        { id: "account", label: t("account.mine"), icon: <UserRound size={16} aria-hidden="true" />, onSelect: () => navigate("/account") },
        ...themeItems,
        { id: "sign-out", label: t("account.signOut"), icon: <LogOut size={16} aria-hidden="true" />, onSelect: () => void navigate("/", { state: { signOut: true } }) },
      ]}
    />
  );
}
