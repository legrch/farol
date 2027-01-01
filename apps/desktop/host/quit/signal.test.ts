import { EventEmitter } from "node:events";
import { describe, expect, it, vi } from "vitest";

import { createCell } from "../cell";
import { createGracefulQuitSignals } from "./signal";
import { createQuitTerminal } from "./terminal";
import { createQuitDrain } from "./drain";

function withoutLauncher() {
  return {
    launcherGone: createCell(false),
    launcherWatched: createCell(false),
    watchLauncher: () => null,
    launcherTimeout: vi.fn(),
  };
}

describe("loss of the launcher", () => {
  function fixture(quitting = false) {
    const signals = new EventEmitter();
    const requestQuit = vi.fn();
    const observe = vi.fn();
    const terminate = vi.fn();
    const record = vi.fn();
    const stop = vi.fn();
    const terminal = createQuitTerminal({
      trace: () => ({ record, flushed: async () => {} }),
      drained: () => false,
      flushStorage: async () => {},
      beforeTerminate: () => {},
      terminate,
    });
    let gone!: () => void;
    const bridge = createGracefulQuitSignals({
      signals,
      requestQuit,
      isQuitting: () => quitting,
      observe,
      launcherGone: createCell(false),
      launcherWatched: createCell(false),
      watchLauncher: (listener) => {
        gone = listener;
        return stop;
      },
      launcherTimeout: () => terminal.run("launcher-timeout"),
    });
    return {
      signals,
      requestQuit,
      observe,
      terminate,
      record,
      bridge,
      gone,
      stop,
    };
  }

  it("remembers EOF before admission without taking over native signals", () => {
    const f = fixture();
    f.gone();
    expect(f.signals.emit("SIGTERM")).toBe(false);
    expect(f.requestQuit).not.toHaveBeenCalled();
    f.bridge.ready();
    f.signals.emit("SIGTERM");
    expect(f.requestQuit).toHaveBeenCalledOnce();
    expect(f.observe.mock.calls).toEqual([
      ["launcher-gone", false],
      ["SIGTERM", true],
    ]);
    f.bridge.dispose();
  });

  it.each([false, true])(
    "bounds Quit once when already quitting is %s",
    async (quitting) => {
      vi.useFakeTimers();
      try {
        const f = fixture(quitting);
        f.bridge.ready();
        f.gone();
        await vi.advanceTimersByTimeAsync(89_999);
        f.gone();
        expect(f.requestQuit).toHaveBeenCalledTimes(quitting ? 0 : 1);
        expect(f.observe.mock.calls).toEqual([["launcher-gone", quitting]]);
        expect(f.record).not.toHaveBeenCalled();
        await vi.advanceTimersByTimeAsync(1);
        expect(f.record.mock.calls).toEqual([
          [{ stage: "terminal", reason: "launcher-timeout", drained: false }],
        ]);
        await vi.advanceTimersByTimeAsync(500);
        expect(f.terminate).toHaveBeenCalledOnce();
        f.bridge.dispose();
      } finally {
        vi.useRealTimers();
      }
    },
  );

  it("releases the watch and deadline on exit", () => {
    vi.useFakeTimers();
    try {
      const f = fixture();
      f.bridge.ready();
      f.gone();
      f.bridge.dispose();
      f.gone();
      vi.advanceTimersByTime(91_000);
      expect(f.stop).toHaveBeenCalledOnce();
      expect(f.record).not.toHaveBeenCalled();
      expect(f.terminate).not.toHaveBeenCalled();
      expect(vi.getTimerCount()).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("desktop graceful signals", () => {
  it.each(["SIGINT", "SIGTERM"] as const)(
    "leaves startup %s handling native until the drain is installed, then quits once",
    async (signal) => {
      const signals = new EventEmitter();
      let quitting = false;
      let releaseChild!: () => void;
      const childExit = new Promise<void>((resolve) => {
        releaseChild = resolve;
      });
      const events: string[] = [];
      const drain = createQuitDrain({
        prepare: async () => undefined,
        deadlineMs: 1_000,
        collect: () => [
          {
            name: "owned-child",
            close: async () => {
              await childExit;
              events.push("child-exited");
            },
          },
        ],
        record: async (receipt) => {
          events.push(receipt.drained ? "drained" : "unconfirmed");
        },
        quit: () => {
          events.push("final-quit");
        },
      });
      const requestQuit = vi.fn(() => {
        events.push("requested-quit");
        quitting = true;
        drain.onBeforeQuit({ preventDefault: () => undefined });
      });
      const bridge = createGracefulQuitSignals({
        signals,
        ...withoutLauncher(),
        requestQuit,
        isQuitting: () => quitting,
      });

      // Startup may never finish. No listener may suppress native signal
      // termination while there is no drain to receive the request.
      expect(signals.listenerCount("SIGINT")).toBe(0);
      expect(signals.listenerCount("SIGTERM")).toBe(0);
      expect(requestQuit).not.toHaveBeenCalled();
      bridge.ready();
      signals.emit(signal);
      expect(requestQuit).toHaveBeenCalledTimes(1);
      expect(events).toEqual(["requested-quit"]);
      signals.emit(signal);
      expect(requestQuit).toHaveBeenCalledTimes(1);
      releaseChild();
      await vi.waitFor(() => expect(drain.state()).toBe("done"));
      expect(events).toEqual([
        "requested-quit",
        "child-exited",
        "drained",
        "final-quit",
      ]);
      bridge.dispose();
      expect(signals.listenerCount("SIGINT")).toBe(0);
      expect(signals.listenerCount("SIGTERM")).toBe(0);
    },
  );

  it("remembers a held signal and asks once when the drain is there", () => {
    const signals = new EventEmitter();
    const requestQuit = vi.fn();
    let quitting = false;
    const create = () =>
      createGracefulQuitSignals({
        signals,
        ...withoutLauncher(),
        requestQuit,
        isQuitting: () => quitting,
      });
    const bridge = create();
    bridge.hold();
    bridge.hold();
    expect(signals.listenerCount("SIGTERM")).toBe(1);
    signals.emit("SIGTERM");
    signals.emit("SIGINT");
    expect(requestQuit).not.toHaveBeenCalled();
    bridge.ready();
    bridge.ready();
    expect(requestQuit).toHaveBeenCalledTimes(1);
    expect(signals.listenerCount("SIGTERM")).toBe(1);
    bridge.dispose();
    // A Quit that began another way already is the answer.
    const late = create();
    late.hold();
    signals.emit("SIGTERM");
    quitting = true;
    late.ready();
    expect(requestQuit).toHaveBeenCalledTimes(1);
    late.dispose();
    expect(signals.listenerCount("SIGTERM")).toBe(0);
  });

  it("does not install listeners if startup was disposed before becoming ready", () => {
    const signals = new EventEmitter();
    const requestQuit = vi.fn();
    const bridge = createGracefulQuitSignals({
      signals,
      ...withoutLauncher(),
      requestQuit,
      isQuitting: () => false,
    });
    bridge.dispose();
    bridge.ready();
    expect(signals.listenerCount("SIGINT")).toBe(0);
    expect(signals.listenerCount("SIGTERM")).toBe(0);
    expect(requestQuit).not.toHaveBeenCalled();
  });

  it("ignores signals after a normal quit has begun", () => {
    const signals = new EventEmitter();
    const requestQuit = vi.fn();
    const bridge = createGracefulQuitSignals({
      signals,
      ...withoutLauncher(),
      requestQuit,
      isQuitting: () => true,
    });
    bridge.ready();
    signals.emit("SIGTERM");
    expect(requestQuit).not.toHaveBeenCalled();
    bridge.dispose();
  });

  it("requests quit once for signals received after startup", () => {
    const signals = new EventEmitter();
    const requestQuit = vi.fn();
    const bridge = createGracefulQuitSignals({
      signals,
      ...withoutLauncher(),
      requestQuit,
      isQuitting: () => false,
    });
    bridge.ready();
    signals.emit("SIGTERM");
    signals.emit("SIGINT");
    expect(requestQuit).toHaveBeenCalledTimes(1);
    bridge.dispose();
  });

  it("keeps a failed child unconfirmed and still reaches final quit", async () => {
    const signals = new EventEmitter();
    const events: string[] = [];
    const drain = createQuitDrain({
      prepare: async () => undefined,
      deadlineMs: 20,
      collect: () => [
        { name: "owned-child", close: () => Promise.reject(new Error("EIO")) },
      ],
      record: async (receipt) => {
        events.push(receipt.drained ? "drained" : "unconfirmed");
      },
      quit: () => {
        events.push("final-quit");
      },
    });
    const bridge = createGracefulQuitSignals({
      signals,
      ...withoutLauncher(),
      requestQuit: () => {
        drain.onBeforeQuit({ preventDefault: () => undefined });
      },
      isQuitting: () => drain.state() !== "idle",
    });
    bridge.ready();
    signals.emit("SIGINT");
    await vi.waitFor(() => expect(drain.state()).toBe("done"));
    expect(events).toEqual(["unconfirmed", "final-quit"]);
    bridge.dispose();
  });
});

describe("graceful signals are observed without changing their outcome", () => {
  it("reports the first signal as handled and a repeat as ignored", () => {
    const signals = new EventEmitter();
    const requestQuit = vi.fn();
    const seen: string[] = [];
    const quit = createGracefulQuitSignals({
      signals,
      ...withoutLauncher(),
      requestQuit,
      isQuitting: () => false,
      observe: (signal, ignored) => {
        seen.push(`${signal}:${ignored}`);
        throw new Error("observer bug");
      },
    });
    quit.ready();
    signals.emit("SIGTERM");
    signals.emit("SIGINT");
    expect(requestQuit).toHaveBeenCalledOnce();
    expect(seen).toEqual(["SIGTERM:false", "SIGINT:true"]);
    quit.dispose();
    expect(signals.listenerCount("SIGTERM")).toBe(0);
  });
});
