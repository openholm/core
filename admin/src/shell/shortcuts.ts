// Every keyboard shortcut that works in the admin ("?" lists every one); "⌘" reads "Ctrl" off a Mac.
// label and where are string keys.
export interface Shortcut {
  keys: string;
  label: string;
  where: string;
}

export const SHORTCUTS: Shortcut[] = [
  { keys: "⌘K", label: "shortcuts.search", where: "shortcuts.where.everywhere" },
  { keys: "⌘\\", label: "shortcuts.fold", where: "shortcuts.where.everywhere" },
  { keys: "⌘S", label: "shortcuts.save", where: "shortcuts.where.editor" },
  { keys: "Alt+↑ / Alt+↓", label: "shortcuts.move", where: "shortcuts.where.editor" },
  { keys: "Esc", label: "shortcuts.preview", where: "shortcuts.where.preview" },
  { keys: "↑ ↓ ↵", label: "shortcuts.open", where: "shortcuts.where.inboxPalette" },
  { keys: "U", label: "shortcuts.unread", where: "shortcuts.where.inbox" },
  { keys: "Delete / ⌘⌫", label: "shortcuts.delete", where: "shortcuts.where.trash" },
  { keys: "⌘↵", label: "shortcuts.newTab", where: "shortcuts.where.palette" },
  { keys: ">", label: "shortcuts.commands", where: "shortcuts.where.palette" },
];

export const isMac = () => typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);

// The keys as this computer writes them.
export const keysFor = (keys: string, mac = isMac()) => (mac ? keys : keys.replaceAll("⌘", "Ctrl+"));
