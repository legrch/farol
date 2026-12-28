import { useEffect, useRef } from "react";
import {
  atDeadline,
  wallClock,
} from "../../../../../src/pkg/deadline/deadline";
import type { FolderFlow } from "./flow";

// A folder check that could not be confirmed is read again after this.
const READ_AGAIN_MS = 5_000;

/** A check whose record never came is read again once its bound has passed. */
export function useReread(
  flow: FolderFlow,
  read: () => Promise<unknown>,
): void {
  const lapsesAt = flow.access.checkLapsesAt();
  const refresh = useRef(read);
  refresh.current = read;
  useEffect(() => {
    if (lapsesAt === null) return;
    let shown = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    // The read releases the check by the clock, so it starts when the clock is
    // at the bound: one started a millisecond early would release nothing.
    const cancel = atDeadline(lapsesAt, wallClock, () => void reread());
    // Only a read, and again while it released nothing: a failed or overtaken
    // one is not the end of it.
    async function reread() {
      await refresh.current().catch(() => null);
      if (shown && flow.access.checkLapsesAt() === lapsesAt)
        timer = setTimeout(reread, READ_AGAIN_MS);
    }
    return () => {
      shown = false;
      cancel();
      clearTimeout(timer);
    };
  }, [lapsesAt, flow]);
}
