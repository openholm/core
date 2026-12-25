import { ChevronDown } from "lucide-react";
import type { ReactNode } from "react";
import { createContext, useContext, useEffect } from "react";
import styles from "./BottomBar.module.css";

export interface PhoneFrame {
  phone: boolean;
  // Opens the sheet with the sections of the screen's rail entry.
  openSections: () => void;
  // The content language switcher: on a phone it stands beside the title of a screen that uses it. Null on a desktop
  // (the top bar has it) and with one language.
  language: ReactNode;
}

interface FrameValue extends PhoneFrame {
  hide: () => () => void;
}

const inert: FrameValue = { phone: false, openSections: () => {}, language: null, hide: () => () => {} };

const PhoneFrameContext = createContext<FrameValue>(inert);

export const PhoneFrameProvider = PhoneFrameContext.Provider;

// What a screen needs of the frame on a phone; inert on a desktop and outside the shell.
export function usePhoneFrame(): PhoneFrame {
  return useContext(PhoneFrameContext);
}

// Hides the top and bottom bars of a phone while the caller is mounted and `on`.
export function useHidePhoneFrame(on: boolean): void {
  const { hide } = useContext(PhoneFrameContext);
  useEffect(() => (on ? hide() : undefined), [on, hide]);
}

// A screen's title. On a phone it is the button that opens the section sheet.
export function PhoneTitle({ children }: { children: ReactNode }) {
  const { phone, openSections } = usePhoneFrame();
  if (!phone) return children;
  return (
    <button type="button" className={styles.title} aria-haspopup="dialog" onClick={openSections}>
      <span className={styles.titleText}>{children}</span>
      <ChevronDown size={18} aria-hidden="true" />
    </button>
  );
}
