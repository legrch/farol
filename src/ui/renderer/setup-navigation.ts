import type { SetupCheckpoint } from "../../../apps/desktop/renderer/checkpoint";
import { computerSetup } from "../../../apps/desktop/renderer/computer/connection/ready";
import { setupCompletionChecks } from "../setup-completion";
import { setupStepCheck } from "./setup-gate";
import { signInPresentation } from "./sign-in-presentation";
import { setupSections } from "./setup-checklist";
import type { SetupChecklistEntry } from "./setup-checklist";
import type { Intent, WindowSnapshot } from "./contract";

export const setupSteps = setupSections;

/** Saved completion and current health are distinct; gates stay current-only. */
export function setupChecklist(
  snapshot: WindowSnapshot,
  inputsChanged = false,
  local: readonly Intent[] = [],
) {
  const settings =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings
      : null;
  const confirmed = setupCompletionChecks(settings, {
    buildId: snapshot.buildId ?? "",
    current:
      snapshot.status === "current" &&
      snapshot.runtime === "ready" &&
      snapshot.update.phase !== "applying",
    signInObservation: snapshot.signInObservation ?? null,
    signInCheck: snapshot.setupSignInCheck ?? null,
  });
  const completed = settings?.setup.journey.dismissed === true;
  let allGatesAllowed = true;
  const entries: readonly SetupChecklistEntry[] = setupSections
    .filter(([step]) => step !== "overview")
    .map(([key, label]) => {
      const step = key as SetupCheckpoint;
      const check = setupStepCheck(
        snapshot,
        step,
        inputsChanged && (step === "connection" || step === "attachment"),
        local,
      );
      // A page signed out after setup is said in its step, with Sign in; it
      // does not undo the setup.
      const allowed = check.allowed || (completed && step === "signin");
      allGatesAllowed = allGatesAllowed && allowed;
      // A live chooser/save can block commands without invalidating a receipt.
      // Live health cannot retain verification through UNKNOWN or stale evidence.
      // A saved runtime that does not run verifies nothing about the connection,
      // whatever was confirmed over it.
      const idle =
        (step === "connection" || step === "attachment") &&
        snapshot.connectionRuntime !== "running";
      const verified =
        !idle &&
        (allowed ||
          // A read-only recheck reports its own outcome in Activity. It cannot
          // revoke a still-current attachment merely by waiting or refusing.
          (step === "attachment" &&
            confirmed[step] &&
            check.state === "refused" &&
            !inputsChanged &&
            settings?.connectors.secureMcp.challenge === null &&
            [...Object.values(snapshot.intents), ...local].some((intent) =>
              /^settings:connector\.verify-app:[a-f0-9]{64}$/u.test(intent.id),
            )) ||
          (check.state === "pending" &&
            confirmed[step] &&
            !(
              inputsChanged &&
              (step === "connection" || step === "attachment")
            )));
      const liveState = verified
        ? "verified"
        : check.state === "pending"
          ? "pending"
          : check.state === "unknown"
            ? "unknown"
            : "needed";
      return {
        step,
        label,
        description: completed
          ? "Completed during setup. " + check.cause
          : check.cause,
        optional: false,
        state: completed ? "verified" : liveState,
        liveState,
        status: completed
          ? "Completed during setup"
          : step === "signin"
            ? verified
              ? "Sign-in checked"
              : signInPresentation(snapshot).label
            : check.cause,
        action: completed || verified ? "Review" : "Set up",
      };
    });
  return {
    completed,
    entries,
    ready: computerSetup(snapshot).ready && allGatesAllowed,
  };
}
