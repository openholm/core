import { ApiError } from "../api/errors";
import { t } from "../i18n/t";

// The core's media storage (the bucket) did not answer: nothing was changed, and a retry may work.
export const storageDown = (err: unknown) => err instanceof ApiError && err.code === "storage_unavailable";

// What a failed Undo of n deleted files says: they are restored one by one, so the ones before the failure are back.
export function undoFailureText(err: unknown, n: number): string {
  if (n === 1) return failureText(err);
  return t(storageDown(err) ? "media.lib.bulk.undoSomeStorage" : "media.lib.bulk.undoSome");
}

// What a failed change of a file says.
export const failureText = (err: unknown) => t(storageDown(err) ? "media.storageDown" : "media.lib.bulk.failed");
