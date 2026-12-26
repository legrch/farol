import type { z } from "zod";
import { sameBuild } from "./record";
import type { AcceptedBuild, Journal, Operation } from "./record";

// The startup decision over an authenticated update operation: what a fresh
// owner may conclude from the observed helper and the installed build. This is
// a pure table. It grants no write, launch, or retry authority.

export type HelperObservation = "live" | "ended" | "unknown";
export type StartupHelperState = "running" | "exited" | "unknown";

export function startupHelperState(
  status: HelperObservation,
): StartupHelperState {
  return status === "live"
    ? "running"
    : status === "ended"
      ? "exited"
      : "unknown";
}

/**
 * Startup decision table (after operation/binding/manifest authentication):
 * phase = none, prepared, predecessor_saved, new_installed, verified,
 * launch_requested, completed, rollback_started, rolled_back, cancelled,
 * cancel_launch_requested, cancel_completed, rollback_launch_requested,
 * rollback_completed. Every phase has exactly the same rows:
 * helper       installed       running       action          mayStart
 * running      any             any           wait            false
 * unknown      any             any           refuse          false
 * exited       neither         any           refuse          false
 * exited       target          target        completed       true
 * exited       target          source/other  completed       false
 * exited       source          source        rolled_back     true
 * exited       source          target/other  rolled_back     false
 * A missing journal means none only inside an authenticated operation; no
 * operation uses the ordinary install/adoption baseline. Historical phases are
 * evidence, never a reason to replay an effect or reopen a settled operation.
 * This pure decision grants no write, launch, or retry authority.
 */
export function installedUpdateStartupDecision(input: {
  phase: z.infer<typeof Journal>["phase"] | null;
  helper: StartupHelperState;
  installed: z.infer<typeof AcceptedBuild>;
  running: Pick<z.infer<typeof AcceptedBuild>, "version" | "buildId">;
  operation: z.infer<typeof Operation>;
}): {
  action: "completed" | "rolled_back" | "wait" | "refuse";
  mayStart: boolean;
} {
  if (input.helper === "running") return { action: "wait", mayStart: false };
  if (input.helper === "unknown") return { action: "refuse", mayStart: false };
  const accepted = [input.operation.target, input.operation.source].find(
    (build) => sameBuild(input.installed, build),
  );
  if (!accepted) return { action: "refuse", mayStart: false };
  return {
    action: sameBuild(accepted, input.operation.target)
      ? "completed"
      : "rolled_back",
    mayStart:
      input.running.buildId === accepted.buildId &&
      input.running.version === accepted.version,
  };
}

// What the clock may have been set by between a record and the last boot.
const CLOCK_STEP_MS = 10 * 60_000;

/**
 * The one row beside the table: a restart that names no helper, from before the
 * last boot. Its helper was never sent a request, which goes out only once its pid
 * is on the disk, so nothing was exchanged. The engine has to come up to end it,
 * and judges it in full; this only lets the source start for that.
 */
export function restartNotBegun(input: {
  phase: z.infer<typeof Journal>["phase"] | null;
  helperNamed: boolean;
  restorePending: boolean;
  installed: z.infer<typeof AcceptedBuild>;
  running: Pick<z.infer<typeof AcceptedBuild>, "version" | "buildId">;
  operation: z.infer<typeof Operation>;
  /** What the folder of the operation holds, and what a restart puts there first. */
  entries: readonly string[];
  bindingFile: string;
  /** Epoch milliseconds: when the record was written, and the Mac last started. */
  writtenAt: number;
  bootedAt: number;
}): boolean {
  const { source } = input.operation;
  return (
    input.phase === null &&
    !input.helperNamed &&
    !input.restorePending &&
    sameBuild(input.installed, source) &&
    input.running.buildId === source.buildId &&
    input.running.version === source.version &&
    input.entries.includes(input.bindingFile) &&
    input.entries.every(
      (name) => name === input.bindingFile || name === "staged.app",
    ) &&
    input.bootedAt - input.writtenAt > CLOCK_STEP_MS
  );
}
