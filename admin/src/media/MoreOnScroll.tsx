import { LoaderCircle } from "lucide-react";
import { useEffect, useRef } from "react";
import styles from "./library.module.css";

export interface MoreOnScrollProps {
  hasMore: boolean;
  loading: boolean;
  onMore: () => void;
  // "Showing 30 of 500 · more load as you scroll".
  text: string;
}

// The end of a long list: when it scrolls into view the next page loads (no total beyond what is loaded).
export function MoreOnScroll({ hasMore, loading, onMore, text }: MoreOnScrollProps) {
  const ref = useRef<HTMLDivElement>(null);
  const more = useRef(onMore);
  more.current = onMore;

  useEffect(() => {
    const el = ref.current;
    if (!hasMore || loading || !el || typeof IntersectionObserver === "undefined") return;
    const io = new IntersectionObserver((entries) => {
      if (entries.some((e) => e.isIntersecting)) more.current();
    }, { rootMargin: "400px" });
    io.observe(el);
    return () => io.disconnect();
  }, [hasMore, loading]);

  if (!hasMore) return null;
  return (
    <div ref={ref} className={styles.more}>
      <LoaderCircle size={14} className={styles.spin} aria-hidden="true" />
      {text}
    </div>
  );
}
