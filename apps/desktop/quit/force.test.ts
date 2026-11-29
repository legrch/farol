import { describe, expect, it, vi } from "vitest";

import { createForceQuit } from "./force";

function setup(options?: { flushed?: () => Promise<void>; drained?: boolean }) {
  const records: unknown[] = [];
  const order: string[] = [];
  const terminate = vi.fn(() => void order.push("terminate"));
  const force = createForceQuit({
    trace: () => ({
      record: (event) => {
        records.push(event);
        order.push("record");
      },
      flushed: options?.flushed ?? (() => Promise.resolve()),
    }),
    drained: () => options?.drained ?? false,
    terminate,
    flushLimitMs: 400,
  });
  return { force, records, order, terminate };
}

const settle = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve();
};

describe("Force Quit", () => {
  it("records that Quit was forced, then ends the process", async () => {
    vi.useFakeTimers();
    try {
      const { force, records, order, terminate } = setup();
      force();
      await vi.advanceTimersByTimeAsync(0);
      expect(records).toEqual([{ stage: "force-quit", drained: false }]);
      expect(order).toEqual(["record", "terminate"]);
      expect(terminate).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("records whether the drain had already been confirmed", async () => {
    const { force, records } = setup({ drained: true });
    force();
    await settle();
    expect(records).toEqual([{ stage: "force-quit", drained: true }]);
  });

  it("never waits more than the flush limit for the trace write", async () => {
    vi.useFakeTimers();
    try {
      const { force, terminate } = setup({
        flushed: () => new Promise(() => {}),
      });
      force();
      await vi.advanceTimersByTimeAsync(399);
      expect(terminate).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1);
      expect(terminate).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("still ends the process when the trace is missing or its write fails", async () => {
    const terminate = vi.fn();
    createForceQuit({
      trace: () => null,
      drained: () => false,
      terminate,
      flushLimitMs: 400,
    })();
    await settle();
    expect(terminate).toHaveBeenCalledTimes(1);
    const failing = setup({ flushed: () => Promise.reject(new Error("x")) });
    failing.force();
    await settle();
    expect(failing.terminate).toHaveBeenCalledTimes(1);
  });

  it("ends the process once however often it is pressed", async () => {
    const { force, records, terminate } = setup();
    force();
    force();
    force();
    await settle();
    expect(records).toHaveLength(1);
    expect(terminate).toHaveBeenCalledTimes(1);
  });

  it("flushes storage and never waits more than the bound for a flush that never resolves", async () => {
    vi.useFakeTimers();
    try {
      const flushStorage = vi.fn(() => new Promise<void>(() => {}));
      const terminate = vi.fn();
      createForceQuit({
        trace: () => ({
          record: () => undefined,
          flushed: () => Promise.resolve(),
        }),
        drained: () => false,
        flushStorage,
        terminate,
      })();
      await vi.advanceTimersByTimeAsync(499);
      expect(flushStorage).toHaveBeenCalledTimes(1);
      expect(terminate).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1);
      expect(terminate).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("starts the storage flush even when the trace throws", async () => {
    const flushStorage = vi.fn(() => Promise.resolve());
    const terminate = vi.fn();
    createForceQuit({
      trace: () => {
        throw new Error("trace unavailable");
      },
      drained: () => false,
      flushStorage,
      terminate,
    })();
    await settle();
    expect(flushStorage).toHaveBeenCalledTimes(1);
    expect(terminate).toHaveBeenCalledTimes(1);
    const recordThrows = vi.fn(() => Promise.resolve());
    createForceQuit({
      trace: () => ({
        record: () => {
          throw new Error("record failed");
        },
        flushed: () => Promise.resolve(),
      }),
      drained: () => false,
      flushStorage: recordThrows,
      terminate,
    })();
    await settle();
    expect(recordThrows).toHaveBeenCalledTimes(1);
  });

  it("latches acceptance before anything else so the graceful exit stands down", () => {
    const order: string[] = [];
    createForceQuit({
      trace: () => {
        order.push("trace");
        return null;
      },
      drained: () => false,
      accept: () => void order.push("accept"),
      terminate: () => undefined,
    })();
    expect(order).toEqual(["accept", "trace"]);
  });
});
