import { createContext, useContext } from "react";

// Hands the drawer a save that started as a field was left; resolves true when it is saved. Closing the drawer waits
// for these, and stays open when one fails, so its error is seen.
export type TrackSave = (save: Promise<boolean>) => void;

export const SaveTrackerContext = createContext<TrackSave>(() => {});

export const useTrackSave = () => useContext(SaveTrackerContext);
