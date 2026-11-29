import { describe, expect, it, vi } from "vitest";

import { createQuitExit } from "./exit";

function setup(options: {
  drained: boolean;
  announced?: boolean;
  recorded?: boolean;
  forced?: boolean;
  gracefulHangs?: boolean;
  flushed?: () => Promise<void>;
  traceMissing?: boolean;
}) {
  const order: string[] = [];
  const records: unknown[] = [];
  const terminate = vi.fn(() => void order.push("terminate"));
  const gracefulExit = vi.fn(() => {
    order.push("graceful");
    // A hung Electron exit never returns control, so nothing after it runs.
  });
  const exit = createQuitExit({
    trace: () =>
      options.traceMissing
        ? null
        : {
            record: (event) => {
              records.push(event);
              order.push("record");
            },
            flushed: options.flushed ?? (() => Promise.resolve()),
          },
    drained: () => options.drained,
    recorded: () => options.recorded ?? options.drained,
    forceAccepted: () => options.forced ?? false,
    announce: () => {
      order.push("announce");
      return options.announced ?? true;
    },
    gracefulExit,
    terminate,
    flushLimitMs: 400,
  });
  return { exit, order, records, terminate, gracefulExit };
}

const settle = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve();
};

describe("Quit exit", () => {
  it("ends a drained Quit at once instead of waiting for a graceful exit that may hang", async () => {
    vi.useFakeTimers();
    try {
      const { exit, order, records, terminate, gracefulExit } = setup({
        drained: true,
      });
      exit();
      await vi.advanceTimersByTimeAsync(0);
      expect(terminate).toHaveBeenCalledTimes(1);
      expect(gracefulExit).not.toHaveBeenCalled();
      expect(records).toEqual([
        { stage: "exit-begin", drained: true, recorded: true, announced: true },
      ]);
      expect(order).toEqual(["announce", "record", "terminate"]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("never lets a slow trace write hold the hard exit for more than the limit", async () => {
    vi.useFakeTimers();
    try {
      const { exit, terminate } = setup({
        drained: true,
        flushed: () => new Promise(() => {}),
      });
      exit();
      await vi.advanceTimersByTimeAsync(399);
      expect(terminate).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1);
      expect(terminate).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("hard-exits even without a trace, and only once", async () => {
    const { exit, terminate } = setup({ drained: true, traceMissing: true });
    exit();
    exit();
    await settle();
    expect(terminate).toHaveBeenCalledTimes(1);
  });

  it("keeps today's graceful exit when the drain was not confirmed", async () => {
    const { exit, order, records, terminate, gracefulExit } = setup({
      drained: false,
    });
    exit();
    expect(gracefulExit).toHaveBeenCalledTimes(1);
    await settle();
    expect(terminate).not.toHaveBeenCalled();
    expect(records).toEqual([
      {
        stage: "exit-begin",
        drained: false,
        recorded: false,
        announced: false,
      },
    ]);
    // No launcher announcement for an unconfirmed drain.
    expect(order).toEqual(["record", "graceful"]);
  });

  it("keeps the graceful exit without a launcher to reap a killed child", async () => {
    const { exit, terminate, gracefulExit } = setup({
      drained: true,
      announced: false,
    });
    exit();
    await settle();
    expect(gracefulExit).toHaveBeenCalledTimes(1);
    expect(terminate).not.toHaveBeenCalled();
  });

  it("requests the storage flush before the hard exit and bounds it with a flush that never resolves", async () => {
    vi.useFakeTimers();
    try {
      const flushStorage = vi.fn(() => new Promise<void>(() => {}));
      const terminate = vi.fn();
      const exit = createQuitExit({
        trace: () => ({
          record: () => undefined,
          flushed: () => Promise.resolve(),
        }),
        drained: () => true,
        recorded: () => true,
        announce: () => true,
        gracefulExit: vi.fn(),
        flushStorage,
        terminate,
      });
      exit();
      await vi.advanceTimersByTimeAsync(0);
      expect(flushStorage).toHaveBeenCalledTimes(1);
      expect(terminate).not.toHaveBeenCalled();
      // The trace and the storage flush share one 500 ms bound.
      await vi.advanceTimersByTimeAsync(499);
      expect(terminate).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1);
      expect(terminate).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("does not wait for the full bound when the flushes finish at once", async () => {
    const terminate = vi.fn();
    createQuitExit({
      trace: () => ({
        record: () => undefined,
        flushed: () => Promise.resolve(),
      }),
      drained: () => true,
      recorded: () => true,
      announce: () => true,
      gracefulExit: vi.fn(),
      flushStorage: () => Promise.resolve(),
      terminate,
    })();
    await settle();
    expect(terminate).toHaveBeenCalledTimes(1);
  });

  it("does not flush storage for a graceful exit", () => {
    const flushStorage = vi.fn(() => Promise.resolve());
    createQuitExit({
      trace: () => null,
      drained: () => false,
      recorded: () => false,
      announce: () => false,
      gracefulExit: vi.fn(),
      flushStorage,
      terminate: vi.fn(),
    })();
    expect(flushStorage).not.toHaveBeenCalled();
  });

  it("keeps the graceful exit when the record phase did not complete, even if the drain was confirmed", async () => {
    const { exit, records, terminate, gracefulExit } = setup({
      drained: true,
      recorded: false,
    });
    exit();
    await settle();
    expect(gracefulExit).toHaveBeenCalledTimes(1);
    expect(terminate).not.toHaveBeenCalled();
    expect(records).toEqual([
      { stage: "exit-begin", drained: true, recorded: false, announced: true },
    ]);
  });

  it("stands down for an accepted Force Quit: no graceful exit, no second terminal action", async () => {
    for (const drained of [false, true]) {
      const { exit, order, gracefulExit, terminate } = setup({
        drained,
        forced: true,
      });
      exit();
      await settle();
      expect(gracefulExit).not.toHaveBeenCalled();
      expect(terminate).not.toHaveBeenCalled();
      expect(order).toEqual([]);
    }
  });
});
