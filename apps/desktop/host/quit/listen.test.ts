import { describe, expect, it, vi } from "vitest";
import { createCell } from "../cell";
import { traceStartupQuit } from "./listen";
import type { QuitTrace } from "./record/trace";

describe("startup Quit trace", () => {
  it("records each Quit with the phase of that moment", () => {
    const listeners: Array<() => void> = [];
    const trace = createCell<QuitTrace | null>(null);
    let phase: "startup" | "running" = "startup";
    traceStartupQuit({
      stateDirectory: () => "/nonexistent-farol-state",
      pid: 1,
      app: {
        prependListener: (_event, listener) => listeners.push(listener),
      },
      trace,
      phase: () => phase,
    });
    const record = vi.fn();
    expect(listeners).toHaveLength(1);
    trace.set({ record } as never);
    phase = "running";
    listeners[0]!();
    expect(record).toHaveBeenCalledWith({
      stage: "before-quit",
      during: "running",
    });
  });

  it("continues untraced when the trace cannot be set up", () => {
    const trace = createCell<QuitTrace | null>({} as never);
    expect(() =>
      traceStartupQuit({
        stateDirectory: () => {
          throw new Error("no state");
        },
        pid: 1,
        app: { prependListener: vi.fn() },
        trace,
        phase: () => "startup",
      }),
    ).not.toThrow();
    expect(trace.get()).toBeNull();
  });
});
