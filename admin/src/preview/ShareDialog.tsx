import { useEffect, useRef, useState } from "react";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import { useShell } from "../shell/context";
import { Button, Checkbox, copyText, InlineAlert, Modal, Segmented, Skeleton, TextField, useToast } from "../ui";
import type { PreviewLink, ShareTtl } from "./api";
import { useShareCalls, useShareLinks, withTheme } from "./api";
import styles from "./preview.module.css";

const TTLS: ShareTtl[] = ["24h", "72h", "168h"];

// "Open in new tab": a fresh 24 h share link in a new tab.
export function useOpenInTab(type: string, entryId: string, theme: string | null) {
  const { site } = useShell();
  const calls = useShareCalls(site.id, type, entryId);
  const toast = useToast();
  return async () => {
    // Opened during the click, so the browser lets it through; pointed at the link once it exists.
    const tab = window.open("", "_blank");
    try {
      const link = await calls.create("24h", true);
      if (tab) {
        tab.opener = null;
        tab.location.href = withTheme(link.url, theme);
      }
    } catch {
      tab?.close();
      toast.push({ message: t("share.createFailed"), tone: "error" });
    }
  };
}

export interface ShareDialogProps {
  open: boolean;
  onClose: () => void;
  type: string;
  entryId: string;
  title: string;
  // The theme chosen in the preview, for the link being made; null: the current one.
  theme: string | null;
}

// Share links of the draft: expiry, copy, the active links with Revoke.
export function ShareDialog({ open, onClose, title, ...rest }: ShareDialogProps) {
  return (
    <Modal open={open} title={t("share.title", { title })} onClose={onClose}>
      <ShareBody {...rest} />
    </Modal>
  );
}

function ShareBody({ type, entryId, theme }: { type: string; entryId: string; theme: string | null }) {
  const { site } = useShell();
  const toast = useToast();
  const links = useShareLinks(site.id, type, entryId, true);
  const calls = useShareCalls(site.id, type, entryId);
  const [ttl, setTtl] = useState<ShareTtl>("24h");
  const [showContact, setShowContact] = useState(true);
  const [created, setCreated] = useState<PreviewLink | null>(null);
  const [creating, setCreating] = useState(false);
  const [createFailed, setCreateFailed] = useState(false);
  // Which Copy shows "Copied": "new" for the link just made, else a row's id; back to Copy after 2 s.
  const [copied, setCopied] = useState<string | null>(null);
  const [copyFailed, setCopyFailed] = useState(false);
  const copiedTimer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(copiedTimer.current), []);
  const [revoking, setRevoking] = useState<string | null>(null);

  async function create() {
    setCreating(true);
    setCreateFailed(false);
    try {
      setCreated(await calls.create(ttl, showContact));
      setCopied(null);
      setCopyFailed(false);
    } catch {
      setCreateFailed(true);
    } finally {
      setCreating(false);
    }
  }

  // key is "new" for the link just made (a failure shows under it), else the row's id (a failure is a toast).
  async function copy(key: string, url: string) {
    const ok = await copyText(url);
    window.clearTimeout(copiedTimer.current);
    setCopied(ok ? key : null);
    if (ok) copiedTimer.current = window.setTimeout(() => setCopied(null), 2000);
    if (key === "new") setCopyFailed(!ok);
    else if (!ok) toast.push({ message: t("link.copyFailed"), tone: "error" });
  }

  // The token holds no theme: the address of an active link takes the chosen one too.
  const themed = (url: string) => (theme === null ? url : withTheme(url, theme));

  async function revoke(id: string) {
    setRevoking(id);
    try {
      await calls.revoke(id);
      toast.push({ message: t("share.revoked"), tone: "success" });
    } catch {
      toast.push({ message: t("share.revokeFailed"), tone: "error" });
    } finally {
      setRevoking(null);
    }
  }

  const rows = links.data ?? [];
  const createdUrl = created ? withTheme(created.url, theme) : "";
  return (
    <div className={styles.share}>
      <div className={styles.shareRow}>
        <Segmented label={t("share.expires")} value={ttl} onChange={(v) => setTtl(v as ShareTtl)} options={TTLS.map((v) => ({ value: v, label: t(`share.ttl.${v}`) }))} />
        <Button variant="primary" loading={creating} onClick={() => void create()}>
          {t("share.create")}
        </Button>
      </div>
      <div>
        <Checkbox label={t("share.showContact")} checked={showContact} onChange={setShowContact} />
        <p className={styles.caption}>{t("share.showContactHint")}</p>
      </div>
      {createFailed && <InlineAlert tone="error">{t("share.createFailed")}</InlineAlert>}
      {created && (
        <div className={styles.created}>
          <div className={`${styles.shareRow} ${styles.linkRow}`}>
            <TextField label={t("share.link")} value={createdUrl} readOnly onFocus={(e) => e.currentTarget.select()} />
            <Button onClick={() => void copy("new", createdUrl)}>
              {copied === "new" ? t("share.copied") : t("share.copy")}
            </Button>
          </div>
          {copyFailed && <InlineAlert tone="error">{t("link.copyFailed")}</InlineAlert>}
          <p className={styles.caption}>{t("share.until", { date: formatDateTime(created.expiresAt) })}</p>
        </div>
      )}
      <section className={styles.links} aria-label={t("share.activeLabel")}>
        <h3 className={styles.linksTitle}>{t("share.active", { n: rows.length })}</h3>
        {links.isPending && <Skeleton height={32} />}
        {links.isError && <InlineAlert tone="error">{t("shell.loadFailed")}</InlineAlert>}
        {rows.length > 0 && (
          <ul className={styles.list}>
            {rows.map((l) => (
              <li key={l.id} className={styles.item}>
                <span className={styles.itemText}>
                  <span>
                    {l.createdByName
                      ? t("share.row", { name: l.createdByName, date: formatDateTime(l.expiresAt) })
                      : t("share.rowAnon", { date: formatDateTime(l.expiresAt) })}
                  </span>
                  <span className={styles.caption}>{l.showContact ? t("share.contactShown") : t("share.contactHidden")}</span>
                </span>
                <span className={styles.itemActions}>
                  {l.url && (
                    <>
                      <Button size="sm" onClick={() => void copy(l.id, themed(l.url!))}>
                        {copied === l.id ? t("share.copied") : t("share.copy")}
                      </Button>
                      <Button size="sm" onClick={() => window.open(themed(l.url!), "_blank", "noopener")}>
                        {t("share.open")}
                      </Button>
                    </>
                  )}
                  <Button size="sm" variant="danger" loading={revoking === l.id} onClick={() => void revoke(l.id)}>
                    {t("share.revoke")}
                  </Button>
                </span>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}
