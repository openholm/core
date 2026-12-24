import { t } from "../i18n/t";
import styles from "./BrandMark.module.css";

interface Props {
  size: 26 | 36;
  // The installation's product name; "" while none is set.
  name: string;
  logo?: string | null;
  logoDark?: string | null;
  // The logo already spells the name, so no name text goes beside it.
  logoHasName: boolean;
  uppercase?: boolean;
  // false: the caller places the name text itself (see brandText).
  showName?: boolean;
}

// The text beside the mark, or null when the logo says it already.
export function brandText(name: string, hasLogo: boolean, logoHasName: boolean, uppercase = false): string | null {
  if (hasLogo && logoHasName) return null;
  const text = name !== "" ? name : t("brand.name");
  return uppercase ? text.toUpperCase() : text;
}

// The mark of the product in a bar or a card: the logo when there is one, else the ink square with the first letter
// of the name ("O" while none is set), then the name. The dark logo shows under a dark theme, picked by CSS so the
// "system" theme follows the OS without a script.
export function BrandMark({ size, name, logo, logoDark, logoHasName, uppercase, showName = true }: Props) {
  const light = logo || logoDark || null;
  const dark = logoDark || logo || null;
  const text = showName ? brandText(name, light !== null, logoHasName, uppercase) : null;
  // The name text beside the logo already says it (the caller may place that text); alone, the logo carries the name.
  const alt = brandText(name, true, logoHasName) !== null ? "" : name !== "" ? name : t("brand.name");
  const dims = { height: size, maxWidth: size * 4 };
  return (
    <>
      {light === null ? (
        <span className={`${styles.square} ${size === 36 ? styles.large : styles.small}`} aria-hidden="true">
          {(name !== "" ? (Array.from(name)[0] ?? "O") : "O").toUpperCase()}
        </span>
      ) : light === dark ? (
        <img className={styles.logo} src={light} alt={alt} style={dims} />
      ) : (
        <>
          <img className={`${styles.logo} ${styles.light}`} src={light} alt={alt} style={dims} />
          <img className={`${styles.logo} ${styles.dark}`} src={dark ?? light} alt={alt} style={dims} />
        </>
      )}
      {text !== null && (name === "" ? text : <span className={styles.text}>{text}</span>)}
    </>
  );
}
