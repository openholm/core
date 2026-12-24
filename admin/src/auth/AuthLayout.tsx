import type { ReactNode } from "react";
import { BrandMark, brandText } from "../brand/BrandMark";
import { noBrand, useAuthState } from "./useSession";
import styles from "./auth.module.css";

// The centred card every pre-session screen sits in. It wears the installation's brand when the state is known, and
// the plain product mark when it is not (the state call may have failed: a reset or invite link must still work).
export function AuthLayout({ children }: { children: ReactNode }) {
  const brand = useAuthState().data?.brand ?? noBrand;
  const text = brandText(brand.name, !!(brand.logo || brand.logoDark), brand.logoHasName);
  return (
    <main className={styles.page}>
      <div className={styles.card}>
        <header className={styles.brand}>
          <BrandMark size={36} name={brand.name} logo={brand.logo} logoDark={brand.logoDark} logoHasName={brand.logoHasName} showName={false} />
          <div>
            {text !== null && <div className={styles.name}>{text}</div>}
            <div className={styles.host}>{window.location.host}</div>
          </div>
        </header>
        {children}
      </div>
    </main>
  );
}
