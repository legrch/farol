import {
  createQuitTrace,
  type QuitTrace,
  type QuitTracePhase,
} from "./record/trace";

/**
 * The first Quit listener of the process, so startup and recovery Quits are
 * traced too. Observational: it never prevents, delays or changes a Quit.
 */
export function traceStartupQuit(
  ports: Readonly<{
    stateDirectory: () => string;
    pid: number;
    app: Readonly<{
      prependListener: (event: "before-quit", listener: () => void) => unknown;
    }>;
    trace: Readonly<{
      get: () => QuitTrace | null;
      set: (trace: QuitTrace | null) => void;
    }>;
    phase: () => QuitTracePhase;
  }>,
): void {
  try {
    ports.trace.set(
      createQuitTrace({ directory: ports.stateDirectory(), pid: ports.pid }),
    );
    ports.app.prependListener("before-quit", () =>
      ports.trace
        .get()
        ?.record({ stage: "before-quit", during: ports.phase() }),
    );
  } catch {
    ports.trace.set(null);
  }
}
