import type { CSSProperties, RefObject } from "react";
import { useLayoutEffect, useState } from "react";

// The gap kept between a popover and the window's edge.
const EDGE = 8;

// Where a field's popover goes (date-time, reference): under the field by its CSS; above it ("up") when it would run
// past the window's bottom and there is more room above; and, when the side it takes is still too short, its height
// bound to that room (maxHeight), its list scrolling. The field is the popover's parent (the positioned wrapper).
// Measured once, on opening.
export interface Placement {
  up: boolean;
  style: CSSProperties | undefined;
}

export function usePlacement(pop: RefObject<HTMLElement | null>): Placement {
  const [placement, setPlacement] = useState<Placement>({ up: false, style: undefined });
  useLayoutEffect(() => {
    const el = pop.current;
    const field = el?.parentElement;
    if (!el || !field) return;
    const box = el.getBoundingClientRect();
    const at = field.getBoundingClientRect();
    const below = window.innerHeight - at.bottom - EDGE;
    const above = at.top - EDGE;
    if (box.height === 0 || box.height <= below) return; // fits, or nothing measured (no layout)
    const up = above > below;
    const room = Math.max(0, Math.floor(up ? above : below));
    setPlacement({ up, style: box.height > room ? { maxHeight: room } : undefined });
    // Once, on opening.
  }, []);
  return placement;
}
