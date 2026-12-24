import { FAROL_MODEL_ENABLED } from "../host/features";
import type { createBridge } from "../runtime/bridge";
import type { createContextHost } from "./context";

// The context stage of a launch. With Farol's model route off nothing is
// started for it: nothing listens, no token is made, and the context store
// stays as an earlier build left it. The E2E lanes drive that store's fixture
// and watch the caller relay, so they get both; the runtime, which listens on
// loopback, follows the switch alone.
export async function startContextStage(
  done: Readonly<{
    contextHost: Pick<
      ReturnType<typeof createContextHost>,
      | "leaveContextStore"
      | "initializeCodexContextController"
      | "reconcileContextAfterRestart"
      | "initializeRouteBRuntime"
    >;
    bridge: Pick<ReturnType<typeof createBridge>, "initializeCallerRelay">;
  }>,
  environment: Readonly<Record<string, string | undefined>>,
  proceed: () => void,
): Promise<void> {
  if (!FAROL_MODEL_ENABLED && environment.FAROL_E2E !== "1") {
    done.contextHost.leaveContextStore();
    return;
  }
  await done.contextHost.initializeCodexContextController();
  proceed();
  await done.contextHost.reconcileContextAfterRestart();
  proceed();
  await done.bridge.initializeCallerRelay();
  proceed();
  if (FAROL_MODEL_ENABLED) await done.contextHost.initializeRouteBRuntime();
}
