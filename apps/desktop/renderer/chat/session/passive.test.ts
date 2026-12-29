import { expect, it, vi } from "vitest";
import { snapshot } from "../../../../../tests/renderer/adopt-fixture";
import { createPassiveReads } from "./passive";

it("preserves the first delay when the attempt expires before the timer", () => {
  vi.useFakeTimers();
  try {
    let current = true;
    const observe = vi.fn();
    const state = snapshot({ route: "loaded", runtime: "ready" });
    const reads = createPassiveReads(
      {
        snapshot: () => state,
        timers: { set: setTimeout, clear: clearTimeout, now: () => 0 },
        lifecycle: { disposed: () => false, booting: () => false },
      },
      () => current,
      observe,
    );
    reads.scheduleReads();
    expect(vi.getTimerCount()).toBe(1);
    current = false;
    vi.advanceTimersByTime(500);
    expect(observe).not.toHaveBeenCalled();
    current = true;
    reads.scheduleReads();
    vi.advanceTimersByTime(500);
    expect(observe).toHaveBeenCalledTimes(1);
  } finally {
    vi.clearAllTimers();
    vi.useRealTimers();
  }
});
