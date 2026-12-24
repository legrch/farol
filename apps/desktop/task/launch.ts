import { FAROL_MODEL_ENABLED } from "../host/features";
import type { createBridge } from "../runtime/bridge";
import type { createContextHost } from "./context";

// What a launch starts for Farol's model route. With the route off nothing
// listens and no token is made, and the context store stays as an earlier build
// left it, unless a fence record stands: that is reconciled as before, so what
// no summary can owe does not stay raised. The E2E lanes drive the store's
// fixture and watch the caller relay, so they get both; the runtime, which
// listens on loopback, follows the switch alone.

type ContextHost = ReturnType<typeof createContextHost>;
type Environment = Readonly<Record<string, string | undefined>>;

const opened = (environment: Environment): boolean =>
  FAROL_MODEL_ENABLED || environment.FAROL_E2E === "1";

/** Once for an engine: the context owner starts over it and settles the last. */
export async function startEngineContext(
  done: Readonly<{
    contextHost: Pick<
      ContextHost,
      | "fenceRecorded"
      | "leaveContextStore"
      | "initializeCodexContextController"
      | "reconcileContextAfterRestart"
    >;
  }>,
  environment: Environment,
  proceed: () => void,
): Promise<void> {
  if (!opened(environment)) {
    const recorded = await done.contextHost.fenceRecorded();
    proceed();
    if (!recorded) {
      done.contextHost.leaveContextStore();
      return;
    }
  }
  await done.contextHost.initializeCodexContextController();
  proceed();
  await done.contextHost.reconcileContextAfterRestart();
  proceed();
}

/** Once for an app run: what serves the route. */
export async function startModelRoute(
  done: Readonly<{
    contextHost: Pick<ContextHost, "initializeRouteBRuntime">;
    bridge: Pick<ReturnType<typeof createBridge>, "initializeCallerRelay">;
  }>,
  environment: Environment,
  proceed: () => void,
): Promise<void> {
  if (!opened(environment)) return;
  await done.bridge.initializeCallerRelay();
  proceed();
  if (FAROL_MODEL_ENABLED) await done.contextHost.initializeRouteBRuntime();
}
