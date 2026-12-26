import type { QueryClient } from "@tanstack/react-query";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { callJSON } from "../api/client";

// Hand-typed client of the forms module's Inbox API: module operations are not in the core's generated
// types. Keep it in step with openholm.com/modules/forms/inbox.go and api.go (messageRow, folderCounts, messageView, ...).

export type Folder = "inbox" | "archive" | "spam";
export type Channel = "email" | "telegram";
export type DeliveryStatus = "queued" | "sent" | "failed" | "skipped";

// One message in the list.
export interface MessageRow {
  id: number;
  formId: number;
  formName: string;
  // The first short text, else the e-mail address, else "Someone".
  sender: string;
  // The first e-mail address in the message; empty when none.
  email: string;
  // The start of the first long text; empty when none.
  snippet: string;
  // UTC, 2006-01-02T15:04:05Z.
  createdAt: string;
  read: boolean;
  // Plain-language reason of an automatic Spam; empty for a message moved there by hand.
  spamReason: string;
}

export interface MessagesPage {
  messages: MessageRow[];
  // Cursor of the next page; empty on the last.
  next: string;
}

export interface FolderCounts {
  inbox: number;
  // Inbox messages not opened yet.
  unread: number;
  archive: number;
  spam: number;
}

export interface FormFolders extends FolderCounts {
  id: number;
  name: string;
}

export interface Folders {
  all: FolderCounts;
  forms: FormFolders[];
  // Spam of today that was counted but not stored.
  blocked: number;
}

export interface Delivery {
  channel: Channel;
  status: DeliveryStatus;
  attempts: number;
  // The short error of a failed send, or why the channel was skipped.
  lastError: string;
  updatedAt: string;
  // The server's word on whether Retry would send it again: failed, or queued with no job behind it.
  retryable: boolean;
}

// A field of the message as sent, with the label of the sender's language.
export interface FieldValue {
  key: string;
  label: string;
  type: string;
  value: string;
}

export interface Message {
  id: number;
  formId: number;
  formName: string;
  folder: Folder;
  spamReason: string;
  read: boolean;
  sender: string;
  email: string;
  createdAt: string;
  locale: string;
  pagePath: string;
  // The page's address on the site's main host.
  pageUrl: string;
  fields: FieldValue[];
  deliveries: Delivery[];
  note: string;
  // Empty when the note was never written.
  noteUpdatedAt: string;
  // Display name of the person who wrote the note; empty when unknown.
  noteUpdatedBy: string;
}

export interface MessagePatch {
  read?: boolean;
  folder?: Folder;
  // Up to 1000 characters; empty clears it.
  note?: string;
}

// The longest private note, in characters.
export const NOTE_MAX = 1000;

const base = (site: number) => `/modules/forms/${site}`;

export const foldersKey = (site: number) => ["inbox-folders", site] as const;
export const listKey = (site: number) => ["inbox-list", site] as const;
export const messageKey = (site: number, id: number) => ["inbox-message", site, id] as const;

// Counts of every folder; refreshed when anything moves.
export function useFolders(site: number) {
  return useQuery({ queryKey: foldersKey(site), queryFn: () => callJSON<Folders>("GET", `${base(site)}/folders`) });
}

// Pages of one folder (of one form, or of all), newest first; each page names the cursor of the next.
export function useMessageList(site: number, folder: Folder, form: number) {
  return useInfiniteQuery({
    queryKey: [...listKey(site), folder, form],
    initialPageParam: "",
    queryFn: ({ pageParam }) => {
      const q = new URLSearchParams({ folder });
      if (form !== 0) q.set("form", String(form));
      if (pageParam !== "") q.set("cursor", pageParam);
      return callJSON<MessagesPage>("GET", `${base(site)}/messages?${q}`);
    },
    getNextPageParam: (last) => (last.next === "" ? undefined : last.next),
  });
}

// The newest unread Inbox messages of every form (the bell), when asked for.
export function useUnreadMessages(site: number, enabled: boolean, limit = 10) {
  return useQuery({
    queryKey: [...listKey(site), "unread", limit],
    enabled,
    queryFn: () => callJSON<MessagesPage>("GET", `${base(site)}/messages?unread=1&limit=${limit}`),
  });
}

// Counts, the list, the sidebar badge and the bell follow a change of a message. The open message is not read again:
// reading it marks it read, which would undo "Mark unread".
export function refreshInbox(client: QueryClient, site: number) {
  void client.invalidateQueries({ queryKey: foldersKey(site) });
  void client.invalidateQueries({ queryKey: listKey(site) });
  void client.invalidateQueries({ queryKey: ["manifest", site] });
  void client.invalidateQueries({ queryKey: ["counts", site] });
}

// One message. Reading it marks it read on the server, so the answer is kept until the screen is left (a later read
// would mark it read again after "Mark unread"), and the other views are refreshed once it is in.
export function useMessage(client: QueryClient, site: number, id: number) {
  return useQuery({
    queryKey: messageKey(site, id),
    staleTime: Infinity,
    queryFn: async () => {
      const m = await callJSON<Message>("GET", `${base(site)}/messages/${id}`);
      refreshInbox(client, site);
      return m;
    },
  });
}

// The separator of a CSV export: semicolon suits Excel with European regional settings.
export type CsvSep = "comma" | "semicolon";

// The address of the CSV export of a folder (of one form, or of all); a plain link, the session cookie signs it.
export function exportUrl(site: number, folder: Folder, form: number, sep: CsvSep): string {
  const q = new URLSearchParams({ folder });
  if (form !== 0) q.set("form", String(form));
  q.set("sep", sep);
  return `/api/v1${base(site)}/messages.csv?${q}`;
}

export const inboxCalls = (site: number) => ({
  patch: (id: number, body: MessagePatch) => callJSON<Message>("PATCH", `${base(site)}/messages/${id}`, body),
  remove: (id: number) => callJSON<void>("DELETE", `${base(site)}/messages/${id}`),
  // Deletes the Spam folder of every form (form 0) or of one; answers how many messages went.
  emptySpam: (form: number) => callJSON<{ deleted: number }>("POST", `${base(site)}/spam/empty`, { form }),
  retry: (id: number, channel: Channel) =>
    callJSON<{ status: DeliveryStatus }>("POST", `${base(site)}/messages/${id}/deliveries/${channel}/retry`),
});
