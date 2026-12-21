import { useEffect, useState } from "react";
import { useNavigate } from "react-router";
import { api } from "../api/client";
import { ApiError, unwrap } from "../api/errors";
import type { UrlMode } from "../content/address";
import { slugify } from "../content/draft";
import { t } from "../i18n/t";
import { NotFound } from "../shell/Placeholders";
import { UrlModeSelect } from "../settings/UrlModeSelect";
import { useShell } from "../shell/context";
import { Button, InlineAlert, Select, TextField } from "../ui";
import { useThemes } from "./api";
import styles from "./sites.module.css";

// The domain new sites live under: the admin's host without its first label (admin.example.com → example.com,
// admin.localhost → localhost).
export function mainDomain(host: string): string {
  const labels = host.split(".");
  return labels.length >= 3 || (labels.length === 2 && labels[1] === "localhost") ? labels.slice(1).join(".") : host;
}

interface Form {
  name: string;
  host: string;
  defaultLocale: string;
  theme: string;
  urlMode: UrlMode;
}

// /settings/sites/new (one form): name, address, default language, language in addresses, theme. The new site opens
// at once on its Pages.
export function NewSite() {
  const { me } = useShell();
  if (!me.isOwner) return <NotFound />;
  return <NewSiteForm />;
}

function NewSiteForm() {
  const navigate = useNavigate();
  const themes = useThemes();
  const domain = mainDomain(window.location.hostname);
  const [form, setForm] = useState<Form>({ name: "", host: "", defaultLocale: "en", theme: "", urlMode: "unprefixed" });
  // The address follows the name until someone types in it.
  const [hostTouched, setHostTouched] = useState(false);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [failed, setFailed] = useState(false);
  const [busy, setBusy] = useState(false);

  const firstTheme = themes.data?.[0]?.id;
  useEffect(() => {
    if (firstTheme) setForm((f) => (f.theme === "" ? { ...f, theme: firstTheme } : f));
  }, [firstTheme]);

  const set = (field: Exclude<keyof Form, "urlMode">, value: string) => {
    setForm((f) => {
      const next = { ...f, [field]: value };
      if (field === "name" && !hostTouched) {
        // A host label is at most 63 characters (RFC 1035).
        const slug = slugify(value, 63);
        next.host = slug ? `${slug}.${domain}` : "";
      }
      return next;
    });
    setErrors((e) => {
      const { [`/${field}`]: _gone, ...rest } = e;
      return rest;
    });
  };

  async function create() {
    setBusy(true);
    setFailed(false);
    try {
      const body = { name: form.name.trim(), host: form.host.trim(), defaultLocale: form.defaultLocale.trim(), theme: form.theme, urlMode: form.urlMode };
      const created = unwrap(await api.POST("/sites", { body }));
      // A full load: the admin's Content-Security-Policy (frame-src) lists the sites' origins as they were when the
      // page loaded, so only a fresh one lets the new site's preview in. "/?site=" opens its Pages, empty.
      window.location.assign(`/?site=${created.id}`);
    } catch (err) {
      const found: Record<string, string> = {};
      if (err instanceof ApiError && err.status === 422) for (const e of err.problem?.errors ?? []) if (e.location) found[e.location] ??= e.message ?? "";
      setErrors(found);
      setFailed(Object.keys(found).length === 0);
      setBusy(false);
    }
  }

  const name = form.name.trim();
  const ready = name !== "" && form.host.trim() !== "" && form.defaultLocale.trim() !== "" && form.theme !== "";
  return (
    <form
      className={styles.form}
      onSubmit={(e) => {
        e.preventDefault();
        if (ready) void create();
      }}
    >
      <h1 className={styles.formTitle}>{t("newSite.title")}</h1>
      <p className={styles.lead}>{t("newSite.lead")}</p>
      {failed && <InlineAlert tone="error">{t("newSite.failed")}</InlineAlert>}
      {themes.isError && (
        <InlineAlert tone="error" action={<Button size="sm" onClick={() => void themes.refetch()}>{t("common.retry")}</Button>}>
          {t("newSite.themesFailed")}
        </InlineAlert>
      )}
      <TextField label={t("newSite.name")} hint={t("newSite.nameHint")} error={errors["/name"]} value={form.name} maxLength={200} onChange={(e) => set("name", e.target.value)} />
      <TextField
        label={t("newSite.host")}
        hint={t("newSite.hostHint", { domain })}
        error={errors["/host"]}
        value={form.host}
        maxLength={253}
        spellCheck={false}
        autoComplete="off"
        onChange={(e) => {
          setHostTouched(true);
          set("host", e.target.value);
        }}
      />
      <TextField
        label={t("newSite.language")}
        hint={t("newSite.languageHint")}
        error={errors["/defaultLocale"]}
        value={form.defaultLocale}
        maxLength={3}
        spellCheck={false}
        autoComplete="off"
        onChange={(e) => set("defaultLocale", e.target.value)}
      />
      <UrlModeSelect value={form.urlMode} onChange={(urlMode) => setForm((f) => ({ ...f, urlMode }))} />
      <Select
        label={t("newSite.theme")}
        required
        error={errors["/theme"]}
        options={(themes.data ?? []).map((th) => ({ value: th.id, label: th.name || th.id }))}
        value={form.theme}
        onChange={(v) => set("theme", v)}
      />
      <div className={styles.footer}>
        <Button variant="ghost" onClick={() => void navigate("/settings/sites")}>
          {t("ui.cancel")}
        </Button>
        <Button type="submit" variant="primary" disabled={!ready} loading={busy}>
          {name ? t("newSite.create", { name }) : t("newSite.createEmpty")}
        </Button>
      </div>
    </form>
  );
}
