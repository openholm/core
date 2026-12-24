import { useEffect, useRef, useSyncExternalStore } from "react";
import { t } from "../i18n/t";
import { Button } from "../ui";
import styles from "./area.module.css";

// Where a "goes live" save stands. Settings and menus have no drafts: what is saved is on the website at once.
export type SaveState =
  | { kind: "idle" }
  | { kind: "saving" }
  // The server refused it (422): how many problems, and the name of the first field.
  | { kind: "invalid"; count: number; field: string }
  // No answer, or a 5xx: nothing changed on the website.
  | { kind: "failed" }
  // Menus only: the slot changed since it was loaded (409).
  | { kind: "conflict" };

export interface SaveBarProps {
  // What the bar talks about: the words differ ("old settings" / "old menu").
  what: "settings" | "menu";
  changes: number;
  // Absent for installation-wide settings, which go live for the whole admin and no one website.
  host?: string;
  state: SaveState;
  online: boolean;
  onDiscard: () => void;
  onSave: () => void;
  onReload?: () => void;
}

const subscribe = (cb: () => void) => {
  window.addEventListener("online", cb);
  window.addEventListener("offline", cb);
  return () => {
    window.removeEventListener("online", cb);
    window.removeEventListener("offline", cb);
  };
};

// Whether the browser thinks it is online.
export function useOnline(): boolean {
  return useSyncExternalStore(
    subscribe,
    () => navigator.onLine,
    () => true,
  );
}

// Runs save once the connection is back, when a save was asked for while offline.
export function useSaveWhenOnline(online: boolean, save: () => void): () => void {
  const waiting = useRef(false);
  const saveRef = useRef(save);
  saveRef.current = save;
  useEffect(() => {
    if (online && waiting.current) {
      waiting.current = false;
      saveRef.current();
    }
  }, [online]);
  return () => {
    if (online) saveRef.current();
    else waiting.current = true;
  };
}

const plural = (n: number, one: string, other: string) => (n === 1 ? t(one) : t(other, { n }));

// The bar under a settings group or a menu while it has unsaved changes, with its error states.
export function SaveBar({ what, changes, host, state, online, onDiscard, onSave, onReload }: SaveBarProps) {
  const menu = what === "menu";
  const kept = changes === 1 ? t(menu ? "savebar.keptOneMenu" : "savebar.keptOne") : t(menu ? "savebar.keptOtherMenu" : "savebar.keptOther", { n: changes });
  let text;
  let primary = (
    <Button variant="primary" onClick={onSave} loading={state.kind === "saving"}>
      {t("savebar.save")}
    </Button>
  );
  if (state.kind === "conflict") {
    text = (
      <>
        <b>{t("savebar.conflict")}</b> {t("savebar.conflictBody")}
      </>
    );
    primary = (
      <Button variant="primary" onClick={onReload}>
        {t("savebar.reload")}
      </Button>
    );
  } else if (!online) {
    text = (
      <>
        <b>{t("savebar.offline")}</b> {t("savebar.offlineBody")}
      </>
    );
  } else if (state.kind === "invalid") {
    text = (
      <span className={styles.problem}>
        <b>{plural(state.count, "savebar.problem.one", "savebar.problem.other")}</b>{" "}
        {t(menu ? "savebar.problemBodyMenu" : "savebar.problemBody", { field: state.field })}
      </span>
    );
  } else if (state.kind === "failed") {
    text = (
      <>
        <b>{t("savebar.failed")}</b> {t("savebar.failedBody")} {kept}
      </>
    );
    primary = (
      <Button variant="primary" onClick={onSave}>
        {t("savebar.tryAgain")}
      </Button>
    );
  } else {
    text = (
      <>
        <b>{plural(changes, "savebar.change.one", "savebar.change.other")}</b>{" "}
        <span className={styles.saveDetail}>{host === undefined ? t("savebar.goesLiveAll") : t(menu ? "savebar.goesLiveMenu" : "savebar.goesLive", { host })}</span>
      </>
    );
  }
  // Read out when the bar's state changes, not on every keystroke that changes the count shown.
  const announce =
    state.kind === "conflict"
      ? `${t("savebar.conflict")}. ${t("savebar.conflictBody")}`
      : !online
        ? `${t("savebar.offline")}. ${t("savebar.offlineBody")}`
        : state.kind === "invalid"
          ? `${plural(state.count, "savebar.problem.one", "savebar.problem.other")}. ${t(menu ? "savebar.problemBodyMenu" : "savebar.problemBody", { field: state.field })}`
          : state.kind === "failed"
            ? `${t("savebar.failed")}. ${t("savebar.failedBody")}`
            : t("savebar.region");
  return (
    <div role="region" aria-label={t("savebar.region")} className={styles.saveBar}>
      <span role="status" className={styles.srOnly}>
        {announce}
      </span>
      <div className={styles.saveText}>{text}</div>
      <Button variant="ghost" onClick={onDiscard} disabled={state.kind === "saving"}>
        {t("savebar.discard")}
      </Button>
      {primary}
    </div>
  );
}
