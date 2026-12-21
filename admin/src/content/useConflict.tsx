import { useState } from "react";
import { ConflictBanner } from "./ConflictBanner";
import type { ConflictInfo } from "./editorState";
import type { Entry } from "./useEntry";

// The 409 banner (A3): who changed the page, and its two ways out. `adopt` takes the server's entry under my draft.
// Render `banner` under the header.
export function useConflict(reload: (() => Promise<void>) | undefined, latest: (() => Promise<Entry | null>) | undefined, adopt: (fresh: Entry) => void) {
  const [conflict, setConflict] = useState<ConflictInfo | null>(null);
  const [resolving, setResolving] = useState(false);

  async function resolve(work: () => Promise<void>) {
    if (resolving) return;
    setResolving(true);
    try {
      await work();
    } finally {
      setResolving(false);
    }
  }

  // Fails with a toast and leaves the banner and the edits in place.
  const onReload = () => void (reload && resolve(reload));
  const onKeepMine = () =>
    void (
      latest &&
      resolve(async () => {
        const fresh = await latest();
        if (!fresh) return;
        setConflict(null);
        adopt(fresh);
      })
    );

  return {
    conflict,
    set: setConflict,
    banner: conflict && <ConflictBanner name={conflict.name} at={conflict.at} busy={resolving} onReload={onReload} onKeepMine={onKeepMine} />,
  };
}
