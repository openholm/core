import { Plus } from "lucide-react";
import { useState } from "react";
import { t } from "../i18n/t";
import { Button } from "../ui";
import { MAX_FIELDS } from "./api";
import type { DraftField } from "./draft";
import { fieldPointer, newField } from "./draft";
import { FieldRow } from "./FieldRow";
import styles from "./forms-builder.module.css";

export interface FieldsCardProps {
  fields: DraftField[];
  locale: string;
  main: string;
  lockedKeys: string[];
  open: ReadonlySet<number>;
  onToggle: (uid: number) => void;
  onOpen: (uid: number) => void;
  onChange: (fields: DraftField[]) => void;
  // Server refusals by absolute pointer.
  errors: Record<string, string>;
}

function moved<T>(items: T[], from: number, to: number): T[] {
  const next = items.slice();
  const [item] = next.splice(from, 1);
  if (item !== undefined) next.splice(to, 0, item);
  return next;
}

// The Fields card of the form builder: rows in the form's order; drag a row by its handle, or use its arrows.
export function FieldsCard(p: FieldsCardProps) {
  const structure = p.locale === p.main;
  const [dragging, setDragging] = useState<number | null>(null);
  const [over, setOver] = useState<{ uid: number; place: "before" | "after" } | null>(null);

  function drop(target: DraftField) {
    const from = p.fields.findIndex((f) => f.uid === dragging);
    const at = p.fields.findIndex((f) => f.uid === target.uid);
    const place = over?.uid === target.uid ? over.place : "before";
    setDragging(null);
    setOver(null);
    if (from < 0 || at < 0 || from === at) return;
    // The index the row has once it left its old place.
    let to = at + (place === "after" ? 1 : 0);
    if (from < to) to--;
    if (to !== from) p.onChange(moved(p.fields, from, to));
  }

  function add() {
    const next = newField(p.fields.map((f) => f.key));
    p.onChange([...p.fields, next]);
    p.onOpen(next.uid);
  }

  const full = p.fields.length >= MAX_FIELDS;
  return (
    <section className={styles.card} aria-labelledby="fields-title">
      <h2 id="fields-title" className={styles.cardTitle}>
        {t("formBuilder.fields")}
      </h2>
      {p.errors["/fields"] && <p className={styles.error}>{p.errors["/fields"]}</p>}
      {p.fields.length === 0 ? (
        <p className={styles.help}>{t("formBuilder.fields.empty")}</p>
      ) : (
        <ul className={styles.rows}>
          {p.fields.map((f, i) => {
            const own: Record<string, string> = {};
            for (const [pointer, message] of Object.entries(p.errors)) {
              const at = fieldPointer(pointer);
              if (at?.index === i) own[at.rest] = message;
            }
            return (
              <FieldRow
                key={f.uid}
                field={f}
                index={i}
                count={p.fields.length}
                locale={p.locale}
                main={p.main}
                locked={f.prevKey !== "" && p.lockedKeys.includes(f.prevKey)}
                open={p.open.has(f.uid)}
                onToggle={() => p.onToggle(f.uid)}
                onChange={(next) => p.onChange(p.fields.map((x) => (x.uid === f.uid ? next : x)))}
                onRemove={() => p.onChange(p.fields.filter((x) => x.uid !== f.uid))}
                onMove={(to) => p.onChange(moved(p.fields, i, to))}
                errors={own}
                otherKeys={p.fields.filter((x) => x.uid !== f.uid).map((x) => x.key)}
                drag={{
                  dragging: dragging === f.uid,
                  marker: dragging !== null && dragging !== f.uid && over?.uid === f.uid ? over.place : undefined,
                  onDragStart: (e) => {
                    setDragging(f.uid);
                    e.dataTransfer?.setData("text/plain", String(f.uid)); // Firefox starts a drag only with data
                  },
                  onDragOver: (e) => {
                    if (dragging === null) return;
                    e.preventDefault();
                    const box = e.currentTarget.getBoundingClientRect();
                    const place = e.clientY > box.top + box.height / 2 && box.height > 0 ? "after" : "before";
                    setOver((o) => (o?.uid === f.uid && o.place === place ? o : { uid: f.uid, place }));
                  },
                  onDrop: (e) => {
                    if (dragging === null) return;
                    e.preventDefault();
                    drop(f);
                  },
                  onDragEnd: () => {
                    setDragging(null);
                    setOver(null);
                  },
                }}
              />
            );
          })}
        </ul>
      )}
      {structure && (
        <div className={styles.addRow}>
          <Button icon={<Plus size={16} />} disabled={full} onClick={add}>
            {t("formBuilder.field.add")}
          </Button>
          {full && <span className={styles.help}>{t("formBuilder.field.max", { max: MAX_FIELDS })}</span>}
        </div>
      )}
    </section>
  );
}
