import { ChevronRight, Plus } from "lucide-react";
import { useNavigate } from "react-router";
import { formatDateTime } from "../content/format";
import { t } from "../i18n/t";
import area from "../settings/area.module.css";
import { PageHead } from "../settings/PageHead";
import { useShell } from "../shell/context";
import { Avatar, Button, InlineAlert, Table } from "../ui";
import type { TableColumn } from "../ui";
import type { SiteRow } from "./api";
import { useSites } from "./api";
import styles from "./sites.module.css";

// /settings/sites: the sites the person may open — name, address, languages, last publish.
// A row opens that site's settings; only the owner sets up new sites.
export function Sites() {
  const { me } = useShell();
  const navigate = useNavigate();
  const sites = useSites();
  const list = sites.data ?? [];
  // The site applies from the location state, like the switcher (shell/site.ts).
  const open = (s: SiteRow) => void navigate("/settings/site", { state: { site: s.id } });

  const columns: TableColumn<SiteRow>[] = [
    {
      key: "site",
      header: t("sites.col.site"),
      render: (s) => (
        <span className={styles.site}>
          <Avatar name={s.name} size="sm" />
          <span className={styles.siteText}>
            <button type="button" className={styles.open} aria-label={t("sites.open", { name: s.name })} onClick={() => open(s)}>
              {s.name}
            </button>
            <span className={styles.host} data-host>
              {s.host}
            </span>
          </span>
        </span>
      ),
    },
    {
      key: "languages",
      header: t("sites.col.languages"),
      width: "160px",
      render: (s) => (
        <span className={`${area.chips} ${area.nowrap}`}>
          {s.locales.map((l) => (
            <span
              key={l.code}
              className={`${area.chip} ${l.code === s.defaultLocale ? area.chipDefault : ""} ${l.hidden ? area.chipHidden : ""}`}
              title={l.code === s.defaultLocale ? t("languages.default") : l.hidden ? t("languages.hidden") : undefined}
            >
              {l.code}
            </span>
          ))}
        </span>
      ),
    },
    {
      key: "published",
      header: t("sites.col.lastPublish"),
      width: "150px",
      render: (s) => (s.lastPublishedAt ? <span className={`${area.mono} ${area.nowrap}`}>{formatDateTime(s.lastPublishedAt)}</span> : <span className={area.muted}>—</span>),
    },
    {
      key: "go",
      header: "",
      width: "32px",
      align: "end",
      render: () => <ChevronRight size={16} className={area.muted} aria-hidden="true" />,
    },
  ];

  const sub = sites.data ? (list.length === 1 ? t("sites.sub.one") : t("sites.sub.other", { n: list.length })) : undefined;
  return (
    <div className={area.page}>
      <PageHead
        crumb={t("sites.crumb")}
        title={t("sites.title")}
        sub={sub}
        actions={
          me.isOwner && (
            <Button variant="primary" icon={<Plus size={16} />} onClick={() => void navigate("/settings/sites/new")}>
              {t("sites.new")}
            </Button>
          )
        }
      />
      <p className={area.intro}>{t("sites.intro")}</p>
      {!me.isOwner && <InlineAlert>{t("sites.ownerOnly")}</InlineAlert>}
      {sites.isError ? (
        <InlineAlert tone="error" action={<Button size="sm" onClick={() => void sites.refetch()}>{t("common.retry")}</Button>}>
          {t("sites.loadFailed")}
        </InlineAlert>
      ) : (
        <Table label={t("sites.title")} columns={columns} rows={list} getKey={(s) => s.id} loading={sites.isPending} />
      )}
    </div>
  );
}
