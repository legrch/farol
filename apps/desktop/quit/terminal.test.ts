import { describe, expect, it, vi } from "vitest";

import { createQuitTerminal } from "./terminal";

function setup(
  options: {
    flushed?: () => Promise<void>;
    flushStorage?: () => Promise<void>;
    traceThrows?: boolean;
    drained?: boolean;
    beforeTerminate?: (reason: string) => void;
  } = {},
) {
  const records: unknown[] = [];
  const terminate = vi.fn();
  const flushSpy = vi.fn(options.flushStorage ?? (() => Promise.resolve()));
  const terminal = createQuitTerminal({
    trace: () => {
      if (options.traceThrows) throw new Error("trace unavailable");
      return {
        record: (event) => void records.push(event),
        flushed: options.flushed ?? (() => Promise.resolve()),
      };
    },
    drained: () => options.drained ?? false,
    flushStorage: flushSpy,
    beforeTerminate: options.beforeTerminate ?? (() => undefined),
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

  it("holds the minimum storage wait after trace and storage rejection", async () => {
    vi.useFakeTimers();
    try {
      const { terminal, terminate } = setup({
        flushStorage: async () => {
          throw new Error("storage failed");
        },
        flushed: async () => {
          throw new Error("trace failed");
        },
      });
      terminal.run("drained-exit");
      await vi.advanceTimersByTimeAsync(0);
      expect(terminate).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(200);
      expect(terminate).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("never waits more than the overall bound for a flush that never resolves", async () => {
    vi.useFakeTimers();
    try {
      const { terminal, terminate } = setup({
        flushed: () => new Promise(() => {}),
        flushStorage: () => new Promise<void>(() => {}),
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
      await vi.advanceTimersByTimeAsync(499);
      expect(beforeTerminate).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1);
      expect(order).toEqual(["observe:drained-exit", "terminate"]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("still terminates when the observer throws", async () => {
    vi.useFakeTimers();
    try {
      const { terminal, terminate } = setup({
        beforeTerminate: () => {
          throw new Error("observer failed");
        },
      });
      terminal.run("drained-exit");
      await vi.advanceTimersByTimeAsync(200);
      expect(terminate).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
    }
  });
});
