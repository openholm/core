import styles from "./Skeleton.module.css";

export interface SkeletonProps {
  width?: number | string;
  height?: number | string;
  shape?: "line" | "circle" | "block";
}

// Shape of content that is still loading; decorative, so hidden from assistive tech.
export function Skeleton({ width, height, shape = "line" }: SkeletonProps) {
  return <span aria-hidden="true" className={`${styles.skeleton} ${styles[shape]}`} style={{ width, height }} />;
}
