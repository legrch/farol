import { describe, expect, it, vi } from "vitest";

import { createQuitDrain } from "./drain";
import { createQuitExit } from "./exit";
import { createRecordGate } from "./gate";

describe("record gate", () => {
  it("arbitrates Force Quit and drained removal once, including a late record", () => {
    const forced = createRecordGate();
    expect(forced.claimForce()).toBe(true);
    expect(forced.claimRemoval()).toBe(false);
    const draining = createRecordGate();
    expect(draining.claimRemoval()).toBe(true);
    expect(draining.claimForce()).toBe(false);
    const expired = createRecordGate();
    expired.observe({ stage: "record-end", result: "timed-out" });
    expect(expired.claimRemoval()).toBe(false);
    expect(expired.claimForce()).toBe(true);
  });

  it("is complete only for a recorded result with the marker removed", () => {
    const gate = createRecordGate();
    expect(gate.complete()).toBe(false);
    gate.observe({ stage: "record-end", result: "recorded" });
    expect(gate.complete()).toBe(false);
    gate.markerRemoved(true);
    expect(gate.complete()).toBe(true);
    for (const result of ["timed-out", "failed"] as const) {
      const other = createRecordGate();
      other.markerRemoved(true);
      other.observe({ stage: "record-end", result });
      expect(other.complete()).toBe(false);
    }
  });

  it("a marker removal that resolves after the deadline says the Quit is unconfirmed and takes the graceful path", async () => {
    vi.useFakeTimers();
    try {
      const gate = createRecordGate();
      const announce = vi.fn(() => true);
      const gracefulExit = vi.fn();
      const run = vi.fn();
      let drainedFlag = false;
      const exit = createQuitExit({
        trace: () => null,
        drained: () => drainedFlag,
        recorded: () => gate.complete(),
        launcherGone: () => false,
        launcherWatched: () => false,
        announce,
        gracefulExit,
        terminal: { run, started: () => false },
      });
      const done = new Promise<void>((resolve) => {
        const drain = createQuitDrain({
          prepare: async () => undefined,
          deadlineMs: 1_000,
          recordReserveMs: 500,
          collect: () => [
            { name: "attachment-staging", close: async () => undefined },
          ],
          observe: (stage) => gate.observe(stage),
          record: async (receipt) => {
            drainedFlag = receipt.drained;
            // The receipt is written, but marker removal outlives the deadline.
            await new Promise((r) => setTimeout(r, 5_000));
            gate.markerRemoved(true);
          },
          quit: () => {
            exit();
            resolve();
          },
        });
        drain.onBeforeQuit({ preventDefault: () => undefined });
      });
      await vi.advanceTimersByTimeAsync(2_000);
      await done;
      expect(drainedFlag).toBe(true);
      expect(announce.mock.calls).toEqual([[false]]);
      expect(run).not.toHaveBeenCalled();
      expect(gracefulExit).toHaveBeenCalledTimes(1);
      // The late completion changes nothing afterwards.
      await vi.advanceTimersByTimeAsync(5_000);
      expect(gate.complete()).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });

  it("a marker removal inside the deadline lets the hard exit run", async () => {
    vi.useFakeTimers();
    try {
      const gate = createRecordGate();
      const announce = vi.fn(() => true);
      const gracefulExit = vi.fn();
      const run = vi.fn();
      let drainedFlag = false;
      const exit = createQuitExit({
        trace: () => null,
        drained: () => drainedFlag,
        recorded: () => gate.complete(),
        launcherGone: () => false,
        launcherWatched: () => false,
        announce,
        gracefulExit,
        terminal: { run, started: () => false },
      });
      const done = new Promise<void>((resolve) => {
        const drain = createQuitDrain({
          prepare: async () => undefined,
          deadlineMs: 1_000,
          recordReserveMs: 500,
          collect: () => [
            { name: "attachment-staging", close: async () => undefined },
          ],
          observe: (stage) => gate.observe(stage),
          record: async (receipt) => {
            drainedFlag = receipt.drained;
            gate.markerRemoved(true);
          },
          quit: () => {
            exit();
            resolve();
          },
        });
        drain.onBeforeQuit({ preventDefault: () => undefined });
      });
      await vi.advanceTimersByTimeAsync(10);
      await done;
      expect(announce).toHaveBeenCalledTimes(1);
      expect(run).toHaveBeenCalledWith("drained-exit");
      expect(gracefulExit).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });
});
