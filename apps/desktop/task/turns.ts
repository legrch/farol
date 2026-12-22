import type {
  RouteBTaskSurfaces,
  RouteBSurfaceAdmission,
} from "../runtime/route";

// The lifecycle of the turns Farol itself submits for a Codex host thread
// (Route B), told apart turn by turn. A turn's end is reported by its own
// `settled`, and a Cancel confirms the stop of the turn it started on; either
// can arrive first, and an aborted turn always settles as unknown. Each turn
// of a task therefore has an identity, and a Cancel takes the identity it
// starts on. The identity is the task route's page-turn epoch, the one the
// Cancel's own effects on the page are checked against: a counter that only
// increases, advanced when a turn is admitted, so "no turn in flight" is a
// value no later turn can reproduce. The two events are ordered by it, not by
// timing:
//
// - a Cancel confirmed for a turn keeps the task `cancelled`: that turn's
//   `settled`, before or after, writes nothing;
// - a turn that settled on its own keeps its result: a Cancel that ends
//   unknown afterwards writes nothing;
// - a Cancel that ended unknown while its turn was in flight (its click may
//   have run) keeps the task unknown: that turn's `settled` afterwards writes
//   unknown, never idle;
// - a Cancel that started on an epoch another turn has since replaced (one
//   that began with no turn in flight included, and one whose successor has
//   already ended) writes nothing, and neither does that turn's `settled` for
//   the next Cancel.
//
// A task with no turn of Farol's ever admitted (an owner Browser task) has
// epoch 0, and its Cancel is applied as it is as long as no turn is admitted.
// Once a turn of that epoch has settled, its settled result stands: a Cancel
// that starts afterwards writes nothing.

type SettledLifecycle = "idle" | "outcome_unknown";

type Turn = {
  epoch: number;
  settled: boolean;
  cancelled: boolean;
  // A Cancel of this turn ended unknown: its click may have run, so the
  // turn's own settlement can no longer say it ended normally.
  cancelUnknown: boolean;
};

export type CancelTicket = Readonly<{
  taskId: string;
  // The route's page-turn epoch when the Cancel started; null without a route.
  epoch: number | null;
  // Whether a turn of that epoch was in flight then.
  inFlight: boolean;
  // Whether a turn of that epoch had already settled then: its settled result
  // is the task's, and a later Cancel writes nothing over it.
  settled: boolean;
}>;

export type TurnLifecyclePorts = Readonly<{
  // The route's own admission of a thread's turn.
  surfaceFor: (threadId: string) => Promise<RouteBSurfaceAdmission>;
  // Writes the task's lifecycle.
  apply: (taskId: string, lifecycle: SettledLifecycle) => void;
  // The task route's page-turn epoch, read now; null when the task has no
  // route. Every admission of a turn advanced it, so a turn is known by it
  // from the moment of its admission, not from the moment the admission ended.
  epoch: (taskId: string) => number | null;
  // The route stops waiting for the turn an admission advanced it for: the
  // admission was refused, or the turn settled (also one that never ran).
  endAdmission: (taskId: string) => void;
  // Publishes whether a turn of the task is in flight: true once the route
  // admitted the turn, false once it settled. Never read back; the lifecycle
  // keeps its own record.
  inFlight: (taskId: string, value: boolean) => void;
}>;

export type TurnLifecycle = Readonly<{
  // What the Route B runtime is given: the admission opens a turn, and its
  // `settled` closes it.
  surfaces: RouteBTaskSurfaces;
  startCancel: (taskId: string) => CancelTicket;
  // Whether the Cancel's result is to be written to the task.
  finishCancel: (
    ticket: CancelTicket,
    result: "cancelled" | "outcome_unknown",
  ) => boolean;
  // The task is gone.
  forget: (taskId: string) => void;
  // Quit. No turn is admitted from this call on; resolves once every turn
  // admitted, or being admitted, before it has reported its end to the task.
  close: () => Promise<void>;
}>;

export function createTurnLifecycle(ports: TurnLifecyclePorts): TurnLifecycle {
  const turns = new Map<string, Turn>();
  // The threads whose turn, admitted or being admitted, has not reported its
  // end. A thread has one at a time: the Route B runtime refuses a second.
  const unended = new Set<string>();
  let closing: Promise<void> | null = null;
  let allEnded = (): void => {};
  const end = (threadId: string): void => {
    unended.delete(threadId);
    if (unended.size === 0) allEnded();
  };
  // The turn of the route's current epoch, if a turn has advanced it: opened
  // the first time its epoch is seen, which is never later than the first
  // Cancel or settlement that can concern it.
  const turnOf = (taskId: string): Turn | null => {
    const epoch = ports.epoch(taskId);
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
  const settle: NonNullable<RouteBTaskSurfaces["settled"]> = (
    threadId,
    state,
  ) => {
    ports.endAdmission(threadId);
    ports.inFlight(threadId, false);
    // A route Quit disposed has no epoch left to read: what is known of the
    // task's last turn stands.
    const turn = turnOf(threadId) ?? turns.get(threadId);
    if (turn) {
      turn.settled = true;
      if (turn.cancelled) return;
    }
    ports.apply(
      threadId,
      state === "outcome_unknown" || turn?.cancelUnknown === true
        ? "outcome_unknown"
        : "idle",
    );
  };
  const atQuit: RouteBSurfaceAdmission = {
    ok: false,
    code: "TASK_ROUTE_UNAVAILABLE",
  };
  return {
    surfaces: {
      surfaceFor: async (threadId) => {
        if (closing) return atQuit;
        unended.add(threadId);
        let admitted: RouteBSurfaceAdmission | undefined;
        try {
          admitted = await ports.surfaceFor(threadId);
          if (admitted.ok) {
            turnOf(threadId);
            ports.inFlight(threadId, true);
          } else ports.endAdmission(threadId);
          // Quit began during this admission, so the turn is never submitted
          // and its task is written so now. A first turn whose surface Quit
          // would not open was saved as running as well.
          if (
            closing &&
            (admitted.ok || admitted.code === "TASK_SURFACE_UNREACHABLE")
          ) {
            settle(threadId, "failed_before_submit");
            admitted = atQuit;
          }
          return admitted;
        } finally {
          if (!admitted?.ok) end(threadId);
        }
      },
      settled: (threadId, state) => {
        try {
          return settle(threadId, state);
        } finally {
          end(threadId);
        }
      },
    },
    startCancel: (taskId) => {
      const turn = turnOf(taskId);
      return {
        taskId,
        epoch: ports.epoch(taskId),
        inFlight: turn !== null && !turn.settled,
        settled: turn !== null && turn.settled,
      };
    },
    finishCancel: (ticket, result) => {
      // Another turn was admitted since the Cancel started (or the task went):
      // whatever this Cancel found is not about the task's current turn.
      if (ports.epoch(ticket.taskId) !== ticket.epoch) return false;
      // The turn had settled before the Cancel started: whatever the Cancel
      // found is not that turn's, and its own result (an unknown one
      // included) is never written over.
      if (ticket.settled) return false;
      if (!ticket.inFlight) return true;
      const turn = turnOf(ticket.taskId);
      if (!turn) return true;
      if (result === "cancelled") {
        turn.cancelled = true;
        return true;
      }
      if (turn.settled) return false;
      turn.cancelUnknown = true;
      return true;
    },
    forget: (taskId) => {
      turns.delete(taskId);
    },
    close: () =>
      (closing ??= new Promise<void>((resolve) => {
        allEnded = resolve;
        if (unended.size === 0) resolve();
      })),
  };
}
