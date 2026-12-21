import { TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import type { components } from "../api/schema";
import { t } from "../i18n/t";
import styles from "./coverage.module.css";

export type Lang = components["schemas"]["LangOut"];

// The five coverage shapes: live, live with edits, never published, source moved on, no entry.
export type Shape = "full" | "half" | "draft" | "old" | "none";

// Outdated wins over Changed: the chip shows ▲ first, because it needs work.
export function shapeOf(l: Pick<Lang, "status" | "changed" | "outdated">): Shape {
  if (l.status === "missing") return "none";
  if (l.outdated) return "old";
  if (l.status === "draft") return "draft";
  return l.changed ? "half" : "full";
}

const words: Record<Shape, string> = {
  full: "ui.status.published",
  half: "ui.status.changed",
  draft: "ui.status.draft",
  old: "lang.outdated",
  none: "lang.missing",
};

// "Outdated", "Changed", … — what a shape means in words.
export const shapeWord = (s: Shape) => t(words[s]);

// One coverage mark; the text next to it or a tooltip carries the meaning.
export function Dot({ shape, label }: { shape: Shape; label?: string }) {
  return label ? (
    <span role="img" aria-label={label} title={label} className={`${styles.dot} ${styles[shape]}`} />
  ) : (
    <span aria-hidden="true" className={`${styles.dot} ${styles[shape]}`} />
  );
}

// The legend of the five shapes (the list footer).
export function Legend() {
  const shapes: Shape[] = ["full", "half", "draft", "old", "none"];
  return (
    <span className={styles.legend}>
      {shapes.map((s) => (
        <span key={s} className={styles.legendItem}>
          <Dot shape={s} />
          {s === "old" ? t("lang.outdatedTranslation") : shapeWord(s)}
        </span>
      ))}
    </span>
  );
}

// The semantic warning badge (a count or "translation"): problems, never a status pill.
export function Warning({ children }: { children: ReactNode }) {
  return (
    <span className={styles.sem}>
      <TriangleAlert size={12} aria-hidden="true" />
      {children}
    </span>
  );
}
