// The gate of Setup: which entity answers for a step, and what a passing step
// proves of the window's actions.
import { signInStep } from "../../../apps/desktop/renderer/chat/session/step";
import type {
  SetupCheckpoint,
  SetupCheckResult,
  StepCheck,
} from "../../../apps/desktop/renderer/checkpoint";
import {
  attachmentStep,
  provenByCheck,
} from "../../../apps/desktop/renderer/computer/check/step";
import {
  connectionStep,
  provenByConnection,
} from "../../../apps/desktop/renderer/computer/connection/step";
import {
  foldersStep,
  provenByFolders,
} from "../../../apps/desktop/renderer/computer/folder/step";
import type { Intent, WindowSnapshot } from "./contract";

const checks: Readonly<Record<SetupCheckpoint, StepCheck>> = {
  signin: signInStep,
  folders: foldersStep,
  connection: connectionStep,
  attachment: attachmentStep,
};

/** The sole Setup gate: only confirmed success for current inputs can advance. */
export function setupStepCheck(
  snapshot: WindowSnapshot,
  step: SetupCheckpoint,
  inputsChanged = false,
  local: readonly Intent[] = [],
): SetupCheckResult {
  return checks[step](snapshot, inputsChanged, local);
}

const provenBySetup = {
  folders: provenByFolders,
  connection: provenByConnection,
  attachment: provenByCheck,
};

/** Whether a passing setup step proves what this action was for. */
export function setupProves(
  intent: Intent,
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
): boolean {
  return (["folders", "connection", "attachment"] as const).some(
    (step) =>
      provenBySetup[step].some((command) =>
        intent.id.startsWith(`settings:${command}:`),
      ) && setupStepCheck(snapshot, step, false, local).state === "success",
  );
}
