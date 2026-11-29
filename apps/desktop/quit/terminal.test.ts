import { describe, expect, it, vi } from "vitest";

import { createQuitTerminal } from "./terminal";

const settle = async () => {
  for (let i = 0; i < 20; i++) await Promise.resolve();
};

function setup(
  options: {
    flushed?: () => Promise<void>;
    flushStorage?: (() => Promise<unknown>) | null;
    traceThrows?: boolean;
    drained?: boolean;
    beforeTerminate?: (reason: string) => void;
  } = {},
) {
  const records: unknown[] = [];
  const terminate = vi.fn();
  const flushStorage =
    options.flushStorage === null
      ? undefined
      : (options.flushStorage ?? (() => Promise.resolve()));
  const flushSpy = flushStorage ? vi.fn(flushStorage) : undefined;
  const terminal = createQuitTerminal({
    trace: () => {
      if (options.traceThrows) throw new Error("trace unavailable");
      return {
        record: (event) => void records.push(event),
        flushed: options.flushed ?? (() => Promise.resolve()),
      };
    },
    drained: () => options.drained ?? false,
    ...(flushSpy ? { flushStorage: flushSpy } : {}),
    ...(options.beforeTerminate
      ? { beforeTerminate: options.beforeTerminate }
      : {}),
    terminate,
  });
  return { terminal, records, terminate, flushSpy };
}

describe("single terminal owner", () => {
  it("records the reason, flushes storage and terminates once", async () => {
    vi.useFakeTimers();
    try {
      const { terminal, records, terminate, flushSpy } = setup();
      terminal.run("force");
      await vi.advanceTimersByTimeAsync(0);
      expect(records).toEqual([
        { stage: "terminal", reason: "force", drained: false },
      ]);
      expect(flushSpy).toHaveBeenCalledTimes(1);
      // The storage flush has no completion signal: a minimum wait applies.
      expect(terminate).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(199);
      expect(terminate).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1);
      expect(terminate).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("holds the end for the minimum storage wait even when every flush answers at once", async () => {
    vi.useFakeTimers();
    try {
      const { terminal, terminate } = setup({
        flushStorage: () => Promise.resolve(),
      });
      terminal.run("drained-exit");
      await settle();
      expect(terminate).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(200);
      expect(terminate).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("ends at once, with no minimum, when there is no storage to flush", async () => {
    const { terminal, terminate } = setup({ flushStorage: null });
    terminal.run("force");
    await settle();
    expect(terminate).toHaveBeenCalledTimes(1);
  });

  it("never waits more than the overall bound for a flush that never resolves", async () => {
    vi.useFakeTimers();
    try {
      const { terminal, terminate } = setup({
        flushed: () => new Promise(() => {}),
        flushStorage: () => new Promise(() => {}),
      });
      terminal.run("force");
      await vi.advanceTimersByTimeAsync(499);
      expect(terminate).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1);
      expect(terminate).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("starts the storage flush even when the trace throws", async () => {
    vi.useFakeTimers();
    try {
      const { terminal, terminate, flushSpy } = setup({ traceThrows: true });
      terminal.run("force");
      await vi.advanceTimersByTimeAsync(300);
      expect(flushSpy).toHaveBeenCalledTimes(1);
      expect(terminate).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("drained hard exit pending, then Force Quit: one timer, one terminate, both reasons traced", async () => {
    vi.useFakeTimers();
    try {
      const { terminal, records, terminate, flushSpy } = setup({
        drained: true,
        flushed: () => new Promise(() => {}),
      });
      terminal.run("drained-exit");
      await vi.advanceTimersByTimeAsync(100);
      terminal.run("force");
      expect(terminal.started()).toBe(true);
      // No second flush and no second timer: the original 500 ms bound holds.
      expect(flushSpy).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(399);
      expect(terminate).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1);
      expect(terminate).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(5_000);
      expect(terminate).toHaveBeenCalledTimes(1);
      expect(records).toEqual([
        { stage: "terminal", reason: "drained-exit", drained: true },
        { stage: "terminal", reason: "force", drained: true },
      ]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("Force Quit pending, then the drain completes: the later run changes nothing but the trace", async () => {
    vi.useFakeTimers();
    try {
      const { terminal, records, terminate, flushSpy } = setup({
        flushed: () => new Promise(() => {}),
      });
      terminal.run("force");
      await vi.advanceTimersByTimeAsync(100);
      terminal.run("exit-after-force");
      expect(flushSpy).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(400);
      expect(terminate).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(5_000);
      expect(terminate).toHaveBeenCalledTimes(1);
      expect(records).toHaveLength(2);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("observation before the end", () => {
  it("hands the starting reason to the observer once, before terminate, within the bound", async () => {
    vi.useFakeTimers();
    try {
      const order: string[] = [];
      const beforeTerminate = vi.fn((reason: string) => {
        order.push(`observe:${reason}`);
      });
      const { terminal, terminate } = setup({
        beforeTerminate,
        flushed: () => new Promise(() => {}),
      });
      terminate.mockImplementation(() => order.push("terminate"));
      terminal.run("drained-exit");
      terminal.run("force");
      await vi.advanceTimersByTimeAsync(499);
      expect(beforeTerminate).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1);
      expect(order).toEqual(["observe:drained-exit", "terminate"]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("still terminates when the observer throws", async () => {
    const { terminal, terminate } = setup({
      flushStorage: null,
      beforeTerminate: () => {
        throw new Error("observer failed");
      },
    });
    terminal.run("drained-exit");
    await settle();
    expect(terminate).toHaveBeenCalledTimes(1);
  });

  it("does nothing extra when no observer port is wired", async () => {
    const { terminal, terminate } = setup({ flushStorage: null });
    terminal.run("drained-exit");
    await settle();
    expect(terminate).toHaveBeenCalledTimes(1);
  });
});
