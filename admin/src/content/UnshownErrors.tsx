import type { Ref } from "react";
import type { FieldErrors } from "../forms/SchemaForm";
import { t } from "../i18n/t";
import { InlineAlert } from "../ui";
import type { BlockDef } from "./draft";
import { blockIndexOf, blockType, defOf } from "./draft";
import styles from "./EntryEditor.module.css";

interface UnshownErrorsProps {
  // Pointers of the errors no field shows.
  pointers: string[];
  errors: FieldErrors;
  blocks: unknown[];
  defs: Record<string, BlockDef>;
  // Theme blocks the site's theme lacks: named by their label, not their type.
  // Locked block types by type (another theme's, or not rendered by the site's theme): their labels.
  unavailable?: Record<string, { label: string }>;
  ref?: Ref<HTMLDivElement>;
}

// Where a pointer into a block points: "Paragraph (block 3)"; undefined for any other pointer.
export function whereOf(pointer: string, blocks: unknown[], defs: Record<string, BlockDef>, unavailable: Record<string, { label: string }> = {}): string | undefined {
  const at = blockIndexOf(pointer);
  if (at < 0) return undefined;
  const block = blocks[at];
  const type = blockType(block);
  const other = type !== undefined && Object.hasOwn(unavailable, type) ? unavailable[type]?.label : undefined;
  const name = defOf(defs, block)?.label ?? other ?? type ?? t("editor.block.unknown");
  return t("editor.errorAt", { block: name, n: at + 1 });
}

// Errors no field shows (text blocks, locked blocks, properties no form renders), listed above the canvas.
export function UnshownErrors({ pointers, errors, blocks, defs, unavailable, ref }: UnshownErrorsProps) {
  return (
    <div ref={ref}>
      <InlineAlert tone="error">
        {pointers.map((p) => {
          const where = whereOf(p, blocks, defs, unavailable);
          return (
            <p key={p} className={styles.orphan}>
              {where && <strong>{where}: </strong>}
              <span>{errors[p]}</span>
            </p>
          );
        })}
      </InlineAlert>
    </div>
  );
}
