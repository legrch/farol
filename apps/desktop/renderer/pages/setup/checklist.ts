import type { SetupCheckpoint } from "../../checkpoint/model";
import { computerSetup } from "../../computer/connection/ready";
import { windowSteps } from "../../checkpoint/completion";
import { setupStepCheck, stepInputsChanged } from "./gate";
import { signInPresentation } from "../../chat/session/presentation";
import { setupSections } from "../../checkpoint/sections";
import { type SetupChecklistEntry } from "./sections";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";

/** Saved completion and current health are distinct; gates stay current-only. */
export function setupChecklist(
  snapshot: WindowSnapshot,
  inputsChanged = false,
  local: readonly Intent[] = [],
) {
  const ready =
    snapshot.configuration?.status === "ready" ? snapshot.configuration : null;
  const { checks } = windowSteps(snapshot);
  const completed = ready?.settings.setup.journey.dismissed === true;
  let allGatesAllowed = true;
  const entries: readonly SetupChecklistEntry[] = setupSections
    .filter(([step]) => step !== "overview")
    .map(([key, label]) => {
      const step = key as SetupCheckpoint;
      const changed = stepInputsChanged(step, inputsChanged);
      const check = setupStepCheck(snapshot, step, changed, local);
      // A page signed out after setup is said in its step, with Sign in; it
      // does not undo the setup.
      const allowed = check.allowed || (completed && step === "signin");
      allGatesAllowed = allGatesAllowed && allowed;
      // A live chooser/save can block commands without invalidating a receipt.
      // Live health cannot retain verification through UNKNOWN or stale evidence.
      const verified =
        allowed || (check.state === "pending" && checks[step] && !changed);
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
