import { useState } from "react";
import { t } from "../../i18n/t";
import { Popover } from "../../media/Popover";
import { Menu } from "../../ui";
import type { ListParams } from "./listParams";
import { ViewName } from "./ViewName";
import type { SavedView } from "./views";
import { useViewCalls } from "./views";
import styles from "./FilterBar.module.css";

interface SaveViewProps {
  site: number;
  type: string;
  params: ListParams;
  // The view the list shows by name, and whether what is shown differs from it now.
  view: SavedView | undefined;
  changed: boolean;
  onSaved: (id: number) => void;
}

// Save view at the end of the filter bar ("Save current view…", "Update “…”"): a name for what is shown;
// with a view applied and changed, Update it or save a new one.
export function SaveView({ site, type, params, view, changed, onSaved }: SaveViewProps) {
  const calls = useViewCalls(site, type);
  const [asNew, setAsNew] = useState(false);
  const create = async (name: string) => onSaved((await calls.create(name, params)).id);

  if (view && changed && !asNew) {
    return (
      <Menu
        label={t("views.saveView")}
        trigger={<span className={styles.saveView}>{t("views.saveView")}</span>}
        align="end"
        items={[
          { id: "update", label: t("views.update", { name: view.name }), onSelect: () => void calls.update(view.id, { params }) },
          { id: "new", label: t("views.saveAsNew"), onSelect: () => setAsNew(true) },
        ]}
      />
    );
  }
  return (
    <Popover key={asNew ? "new" : "save"} label={t("views.saveView")} triggerClass={styles.saveView ?? ""} trigger={t("views.saveView")} startOpen={asNew}>
      {(close) => (
        <ViewName
          onSave={create}
          onDone={() => {
            setAsNew(false);
            close();
          }}
        />
      )}
    </Popover>
  );
}
