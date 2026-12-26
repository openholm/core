import { Extension } from "@tiptap/core";
import type { Node as PMNode } from "@tiptap/pm/model";
import { isHistoryTransaction } from "@tiptap/pm/history";
import { Plugin, PluginKey } from "@tiptap/pm/state";

// Set on the transaction that gives cards the ids the server chose.
export const ADOPT_IDS = "openholmAdoptIds";
// Set on the transaction of a deliberate removal: the person chose Delete.
export const REMOVE_CARD = "openholmRemoveCard";

function cardsOf(doc: PMNode): { ids: Set<string>; count: number } {
  const ids = new Set<string>();
  let count = 0;
  doc.forEach((node) => {
    if (node.type.name !== "openholmBlock") return;
    count++;
    if (typeof node.attrs["id"] === "string") ids.add(node.attrs["id"]);
  });
  return { ids, count };
}

// On a phone a block drawn as a card never goes away by a key, a cut or typing over a selection: a change after which
// one of them is missing is refused whole, unless the person asked for it (Delete, Undo). `on` is asked on every change, so a rotation needs no new editor.
export function keepCards(on: () => boolean): Extension {
  return Extension.create({
    name: "keepCards",
    addProseMirrorPlugins() {
      return [
        new Plugin({
          key: new PluginKey("keepCards"),
          filterTransaction(tr, state) {
            if (!tr.docChanged || !on() || tr.getMeta(ADOPT_IDS) || tr.getMeta(REMOVE_CARD) || isHistoryTransaction(tr)) return true;
            const before = cardsOf(state.doc);
            if (before.count === 0) return true;
            const after = cardsOf(tr.doc);
            return after.count >= before.count && [...before.ids].every((id) => after.ids.has(id));
          },
        }),
      ];
    },
  });
}
