import type { WindowSnapshot } from "../contract/snapshot";
import type { ProductConfigurationSnapshot } from "../../ipc/configuration/contract";
import type { SetupCompletionContext } from "../../ipc/computer/completion";

type Steps = Extract<
  ProductConfigurationSnapshot,
  { status: "ready" }
>["steps"];

function completionContext(snapshot: WindowSnapshot): SetupCompletionContext {
  return {
    connectionRuntime: snapshot.connectionRuntime,
    buildId: snapshot.buildId ?? "",
    current:
      snapshot.status === "current" &&
      snapshot.runtime === "ready" &&
      snapshot.configuration?.status === "ready" &&
      Boolean(snapshot.buildId),
    signInObservation: snapshot.signInObservation ?? null,
    signInCheck: snapshot.setupSignInCheck ?? null,
  };
}

// Keep the saved answer visible when the server turns the running tunnel away.
export function connectionRefused(snapshot: WindowSnapshot) {
  return snapshot.connectionStatus?.state === "action_required";
}

export function windowSteps(snapshot: WindowSnapshot) {
  const context = completionContext(snapshot);
  const steps =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.steps
      : undefined;
  return {
    current: context.current,
    running: context.connectionRuntime === "running",
    checks: setupCompletionChecks(steps, context),
  };
}

export function canFinish(snapshot: WindowSnapshot): boolean {
  return (
    snapshot.configuration?.status === "ready" &&
    !snapshot.configuration.settings.computer.pendingEdit &&
    !connectionRefused(snapshot) &&
    setupCompletionAllowed(
      snapshot.configuration.steps,
      completionContext(snapshot),
    )
  );
}

// Only this window knows the page reading and whether the connector runs.
export function setupCompletionChecks(
  steps: Steps,
  context: SetupCompletionContext,
) {
  const {
    buildId,
    signInObservation: observation,
    signInCheck: check,
  } = context;
  if (!context.current || !buildId || !steps)
    return {
      signin: false,
      folders: false,
      connection: false,
      attachment: false,
    };
  const running = context.connectionRuntime === "running";
  return {
    signin: Boolean(
      steps.signin &&
      observation?.state === "authenticated" &&
      !observation.pending &&
      observation.buildId === buildId &&
      observation.binding &&
      check?.buildId === buildId &&
      check.binding.documentGeneration ===
        observation.binding.documentGeneration &&
      observation.binding.sequence >= check.binding.sequence,
    ),
    folders: steps.folders,
    connection: steps.connection && running,
    attachment: steps.attachment && running,
  };
}

export function setupCompletionAllowed(
  steps: Steps,
  context: SetupCompletionContext,
): boolean {
  return Object.values(setupCompletionChecks(steps, context)).every(Boolean);
}
