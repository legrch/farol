// What is known of the owner's work: which effects keep it busy, what an effect
// without its answer leaves unknown, and which views hold such an outcome.
import {
  UPDATE_BROWSER_STATE_UNKNOWN,
  updateOutcomeUnresolved,
} from "../../../../src/modules/release/contract/installed";
import type { UpdateView } from "../../../../src/modules/release/contract/updater";
import type { Kind } from "./answer.ts";

/** A view that holds no outcome still to be reconciled. */
export function reconciled(view: UpdateView): boolean {
  if (view.phase === "applying") return false;
  if (
    view.phase === "failed" &&
    (view.recoveryRequired || updateOutcomeUnresolved(view.code))
  )
    return false;
  if (
    view.phase === "ready" &&
    view.blockedBy !== UPDATE_BROWSER_STATE_UNKNOWN &&
    updateOutcomeUnresolved(view.blockedBy)
  )
    return false;
  return !("notice" in view && updateOutcomeUnresolved(view.notice?.blockedBy));
}

// What is left unknown of an operation. The outstanding effect tells which one,
// because Go announces several operations with one phase; the phase tells only
// when no effect does.
export function unfinished(
  any: (...kinds: Kind[]) => boolean,
  phase: UpdateView["phase"],
  initialized: boolean,
): Readonly<{ code: string; recoveryRequired: boolean }> | null {
  const unknown = (code: string) => ({ code, recoveryRequired: true });
  const handoffUnknown = unknown("UPDATE_HANDOFF_UNKNOWN");
  const stagingUnknown = unknown("UPDATE_STAGING_OUTCOME_UNKNOWN");
  const recovery = unknown("UPDATE_RECOVERY_UNAVAILABLE");
  const check = { code: "UPDATE_CHECK_FAILED", recoveryRequired: false };
  if (any("restart", "applyOnQuit")) return handoffUnknown;
  // An import keeps its name through the retention that follows it.
  if (any("prepareLocal")) return unknown("UPDATE_LOCAL_IMPORT_UNKNOWN");
  if (any("download", "retain")) return stagingUnknown;
  if (any("skip")) return unknown("UPDATE_SKIP_OUTCOME_UNKNOWN");
  if (any("defer")) return unknown("UPDATE_LATER_OUTCOME_UNKNOWN");
  if (any("recover")) return recovery;
  if (any("discover")) return check;
  if (phase === "applying") return handoffUnknown;
  if (phase === "downloading") return stagingUnknown;
  if (!initialized) return recovery;
  return phase === "checking" ? check : null;
}

// Effects during which Go's owner is busy.
export function works(kind: Kind): boolean {
  return [
    "recover",
    "discover",
    "download",
    "prepareLocal",
    "retain",
    "skip",
    "defer",
    "restart",
  ].includes(kind);
}
