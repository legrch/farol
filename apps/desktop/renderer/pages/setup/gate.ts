// Which entity answers for a setup step, and what a passing step proves of the
// window's actions. When a step is done its own entity says.
import { signInStep } from "../../chat/session/step";
import type {
  SetupCheckpoint,
  SetupCheckResult,
  StepCheck,
} from "../../checkpoint/model";
import { provenByCheck } from "../../computer/check/kinds";
import { attachmentStep } from "../../computer/check/step";
import {
  connectionStep,
  provenByConnection,
} from "../../computer/connection/step";
import { foldersStep } from "../../computer/folder/step";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";

const checks: Readonly<Record<SetupCheckpoint, StepCheck>> = {
  signin: signInStep,
  folders: foldersStep,
  connection: connectionStep,
  attachment: attachmentStep,
};

/** Only these two steps hold inputs that can differ from what was checked. */
export function stepInputsChanged(
  step: SetupCheckpoint,
  inputsChanged: boolean,
): boolean {
  return inputsChanged && (step === "connection" || step === "attachment");
}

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
  connection: provenByConnection,
  attachment: provenByCheck,
};

/** Whether a passing setup step proves what this action was for. */
export function setupProves(
  intent: Intent,
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
): boolean {
  if (intent.id.startsWith("settings:computer.guide-folder:"))
    return (
      intent.guideCheckOnly === true &&
      setupStepCheck(snapshot, "folders", false, local).state === "success"
    );
  return (["connection", "attachment"] as const).some(
    (step) =>
      provenBySetup[step].some((command) =>
        intent.id.startsWith(`settings:${command}:`),
      ) && setupStepCheck(snapshot, step, false, local).state === "success",
  );
}
