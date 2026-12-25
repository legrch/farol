// What a turn's end and a Cancel of it may write to a task, for a test with no
// registry. The rules are Go's (`apps/engine/modules/task/domain/registry/turn.go`, and its
// tests).
type SettledLifecycle = "idle" | "outcome_unknown";

type TableTurn = {
  epoch: number;
  settled: boolean;
  cancelled: boolean;
  // A Cancel of this turn ended unknown: its click may have run, so the
  // turn's own settlement can no longer say it ended normally.
  cancelUnknown: boolean;
};

type CancelTicket = Readonly<{
  taskId: string;
  // The route's page-turn epoch when the Cancel started; null without a route.
  epoch: number | null;
  // Whether a turn of that epoch was in flight then.
  inFlight: boolean;
  // Whether a turn of that epoch had already settled then: its settled result
  // is the task's, and a later Cancel writes nothing over it.
  settled: boolean;
}>;

// What one run knows of each task's latest turn, and what its end and a Cancel
// of it may write. The caller gives the epoch every time: the table reads no
// route.
export function createTurnTable() {
  const turns = new Map<string, TableTurn>();
  // The turn of an epoch, if a turn has advanced it: opened the first time its
  // epoch is seen, which is never later than the first Cancel or settlement
  // that can concern it.
  const turnOf = (taskId: string, epoch: number | null): TableTurn | null => {
    if (epoch === null || epoch === 0) return null;
    const known = turns.get(taskId);
    if (known?.epoch === epoch) return known;
    const opened = {
      epoch,
      settled: false,
      cancelled: false,
      cancelUnknown: false,
    };
    turns.set(taskId, opened);
    return opened;
  };
  return {
    open: (taskId: string, epoch: number): void => {
      turnOf(taskId, epoch);
    },
    // What the turn's end writes; `null` where a confirmed Cancel wrote it.
    settle: (
      taskId: string,
      epoch: number,
      result: "completed" | "outcome_unknown",
    ): SettledLifecycle | null => {
      // With no epoch left to give, what is known of the last turn stands.
      const turn = turnOf(taskId, epoch) ?? turns.get(taskId);
      if (turn) {
        turn.settled = true;
        if (turn.cancelled) return null;
      }
      return result === "outcome_unknown" || turn?.cancelUnknown === true
        ? "outcome_unknown"
        : "idle";
    },
    startCancel: (taskId: string, epoch: number | null): CancelTicket => {
      const turn = turnOf(taskId, epoch);
      return {
        taskId,
        epoch,
        inFlight: turn !== null && !turn.settled,
        settled: turn !== null && turn.settled,
      };
    },
    // Whether the Cancel's result is to be written to the task.
    finishCancel: (
      ticket: CancelTicket,
      epoch: number | null,
      result: "cancelled" | "outcome_unknown",
    ): boolean => {
      // Another turn was admitted since the Cancel started (or the task went):
      // whatever this Cancel found is not about the task's current turn.
      if (epoch !== ticket.epoch) return false;
      // The turn had settled before the Cancel started: whatever the Cancel
      // found is not that turn's, and its own result (an unknown one
      // included) is never written over.
      if (ticket.settled) return false;
      if (!ticket.inFlight) return true;
      const turn = turnOf(ticket.taskId, epoch);
      if (!turn) return true;
      if (result === "cancelled") {
        turn.cancelled = true;
        return true;
      }
      if (turn.settled) return false;
      turn.cancelUnknown = true;
      return true;
    },
    // The task is gone.
    forget: (taskId: string): void => {
      turns.delete(taskId);
    },
  };
}
