import styles from "./Avatar.module.css";

export type AvatarSize = "xs" | "sm" | "md" | "lg" | "xl";

const TONES = ["tone0", "tone1", "tone2", "tone3", "tone4", "tone5"] as const;

function initials(name: string): string {
  const words = name.trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return "?";
  const first = words[0] ?? "";
  const last = words.length > 1 ? (words[words.length - 1] ?? "") : "";
  return (Array.from(first)[0] ?? "") + (Array.from(last)[0] ?? "");
}

// Same name, same colour: a small hash picks the tone.
function toneFor(name: string): (typeof TONES)[number] {
  let hash = 0;
  for (const ch of name) hash = (hash * 31 + (ch.codePointAt(0) ?? 0)) >>> 0;
  return TONES[hash % TONES.length] ?? "tone0";
}

export interface AvatarProps {
  name: string;
  size?: AvatarSize;
  src?: string;
}

export function Avatar({ name, size = "md", src }: AvatarProps) {
  return (
    <span role="img" aria-label={name} className={`${styles.avatar} ${styles[size]} ${styles[toneFor(name)]}`}>
      {src ? <img src={src} alt="" className={styles.image} /> : initials(name).toUpperCase()}
    </span>
  );
}
