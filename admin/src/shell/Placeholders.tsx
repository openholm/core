import { Compass } from "lucide-react";
import { t } from "../i18n/t";
import { EmptyState } from "../ui";

export function NotFound() {
  return <EmptyState icon={<Compass size={24} />} title={t("notFound.title")} description={t("notFound.body")} />;
}
