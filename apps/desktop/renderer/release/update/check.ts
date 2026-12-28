// The check, and the check an opening Updates surface asks for.
import { updateOutcomeUnresolved } from "../../../../../src/modules/release/contract/installed";
import type { Intent } from "../../../../../src/ui/renderer/contract";
import { updateCheckAllowed } from "../../../../../src/ui/renderer/update-eligibility";
import { sendUpdate, type UpdateIntentPorts } from "./send";

export function check(ports: UpdateIntentPorts): Promise<Intent> {
  return sendUpdate(ports, "check", undefined, { kind: "check" });
}

/** Check when an Updates surface opens, unless an effect is retained. */
export function checkOnOpen(
  ports: UpdateIntentPorts,
): Promise<Intent> | undefined {
  const { update: current, intents } = ports.snapshot();
  // Opening the menu observes an existing download/install or retained unknown.
  if (
    intents.update?.state === "pending" ||
    intents.update?.state === "unknown" ||
    (current.phase === "failed" && updateOutcomeUnresolved(current.code)) ||
    !updateCheckAllowed(current)
  )
    return;
  return check(ports);
}

/** An open during boot is remembered, and checked once boot has finished. */
export function createOpenCheck(ports: UpdateIntentPorts) {
  let pendingCheck = false;
  return {
    /** The Updates surface opened: check now, or once boot has finished. */
    requestCheckOnOpen(booting: boolean): void {
      if (booting) pendingCheck = true;
      else void checkOnOpen(ports);
    },
    /** Boot finished: run the check an earlier open requested, unless disposed. */
    async settlePendingCheck(disposed: boolean): Promise<void> {
      if (pendingCheck && !disposed) {
        pendingCheck = false;
        await checkOnOpen(ports);
      }
    },
  };
}
