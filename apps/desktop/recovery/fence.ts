// What Go's reconciliation at a start concluded about the Computer
// connector's execution fence, and whether the connector may be exposed.

export type SummaryFenceRecovery =
  // This launch never opened the context store: every raised fence stays.
  | Readonly<{ status: "untouched" }>
  | Readonly<{ status: "reconciled"; unresolved: number }>
  | Readonly<{
      status: "kept";
      code: "CONTEXT_TASK_UNREADABLE" | "CONTEXT_STORE_UNREADABLE";
    }>
  | Readonly<{
      status: "kept";
      code: "EXECUTION_FENCE_UNRECONCILED";
      // Whether the sentinel record could be raised, so the connector keeps
      // refusing; when it could not, the fence directory itself cannot be
      // written and the launch root is not usable.
      held: boolean;
    }>;

export type ComputerConnectorAdmission =
  | Readonly<{ admissible: true }>
  | Readonly<{ admissible: false; code: "COMPUTER_FENCE_UNHELD" }>;

/**
 * Whether the Computer connector may be exposed at all after a start. The
 * broker refuses while a fence record exists, so a start that reconciled,
 * or that could at least hold the sentinel, leaves the connector to the
 * records. A start that could hold nothing — reconciliation failed and the
 * sentinel could not be written either — has no record to refuse with, and
 * a start whose recovery never ran proves nothing; in both cases the desktop
 * itself refuses to start the connector until a later start recovers.
 */
export function computerConnectorAdmission(
  recovery: SummaryFenceRecovery | null,
): ComputerConnectorAdmission {
  if (recovery === null)
    return { admissible: false, code: "COMPUTER_FENCE_UNHELD" };
  if (
    recovery.status === "kept" &&
    recovery.code === "EXECUTION_FENCE_UNRECONCILED" &&
    !recovery.held
  ) {
    return { admissible: false, code: "COMPUTER_FENCE_UNHELD" };
  }
  return { admissible: true };
}
