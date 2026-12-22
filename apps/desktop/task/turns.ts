import type {
  RouteBTaskSurfaces,
  RouteBSurfaceAdmission,
} from "../runtime/route";
import type { TaskOwner, TaskRef } from "./owner";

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

export type SettledLifecycle = "idle" | "outcome_unknown";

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

// What one run knows of each task's latest turn, and what its end and a Cancel
// of it may write. The caller gives the epoch every time: the table reads no
// route.
export function createTurnTable() {
  const turns = new Map<string, Turn>();
  // The turn of an epoch, if a turn has advanced it: opened the first time its
  // epoch is seen, which is never later than the first Cancel or settlement
  // that can concern it.
  const turnOf = (taskId: string, epoch: number | null): Turn | null => {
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

export type TurnLifecyclePorts = Readonly<{
  // The route's own admission of a thread's turn.
  surfaceFor: (threadId: string) => Promise<RouteBSurfaceAdmission>;
  // Puts an admitted turn in flight and ends it.
  owner: Pick<TaskOwner, "ref" | "launch" | "settle">;
  // The task route's page-turn epoch, read now; null when the task has no
  // route. Every admission of a turn advanced it, so a turn is known by it
  // from the moment of its admission, not from the moment the admission ended.
  epoch: (taskId: string) => number | null;
  // The route stops waiting for the turn an admission advanced it for: the
  // admission was refused, or the turn settled (also one that never ran).
  endAdmission: (taskId: string) => void;
}>;

export type TurnLifecycle = Readonly<{
  // What the Route B runtime is given: the admission launches a turn, and its
  // `settled` ends it.
  surfaces: RouteBTaskSurfaces;
  // Quit. No turn is admitted from this call on; resolves once every turn
  // admitted, or being admitted, before it has reported its end to the task.
  close: () => Promise<void>;
}>;

export function createTurnLifecycle(ports: TurnLifecyclePorts): TurnLifecycle {
  // The task and epoch each launched turn was launched with.
  const launched = new Map<string, { task: TaskRef; epoch: number }>();
  // The threads whose turn, admitted or being admitted, has not reported its
  // end. A thread has one at a time: the Route B runtime refuses a second.
  const unended = new Set<string>();
  let closing: Promise<void> | null = null;
  let allEnded = (): void => {};
  const end = (threadId: string): void => {
    unended.delete(threadId);
    if (unended.size === 0) allEnded();
  };
  const settle: NonNullable<RouteBTaskSurfaces["settled"]> = (
    threadId,
    state,
  ) => {
    ports.endAdmission(threadId);
    const turn = launched.get(threadId);
    launched.delete(threadId);
    // A first turn Quit caught during its admission was never launched.
    const task = turn?.task ?? ports.owner.ref(threadId);
    if (!task) return;
    // A route Quit disposed has no epoch left to read: the launched one does.
    // The owner surfaces its own failed save, and the turn has ended either
    // way, so the answer changes nothing here.
    void ports.owner.settle(
      task,
      ports.epoch(threadId) ?? turn?.epoch ?? 0,
      state === "outcome_unknown" ? "outcome_unknown" : "completed",
    );
  };
  const notSubmitted: RouteBSurfaceAdmission = {
    ok: false,
    code: "TASK_ROUTE_UNAVAILABLE",
  };
  // Whether the owner took the turn: only then may it be submitted. A turn of
  // no task, and a launch that is refused, unanswered or thrown, are not taken.
  const launch = async (
    threadId: string,
    task: TaskRef | null,
  ): Promise<boolean> => {
    if (!task) return false;
    const epoch = ports.epoch(threadId) ?? 0;
    launched.set(threadId, { task, epoch });
    try {
      return (await ports.owner.launch(task, epoch)).status === "done";
    } catch {
      return false;
    }
  };
  return {
    surfaces: {
      surfaceFor: async (threadId) => {
        if (closing) return notSubmitted;
        unended.add(threadId);
        let admitted: RouteBSurfaceAdmission | undefined;
        try {
          // Of the task the turn is for; a thread's first admits it.
          const held = ports.owner.ref(threadId);
          admitted = await ports.surfaceFor(threadId);
          if (!admitted.ok) ports.endAdmission(threadId);
          else if (
            !(await launch(threadId, held ?? ports.owner.ref(threadId)))
          ) {
            settle(threadId, "failed_before_submit");
            admitted = notSubmitted;
          }
          // Quit began during this admission, so the turn is never submitted
          // and its task is written so now. A first turn whose surface Quit
          // would not open was saved as running as well.
          if (
            closing &&
            (admitted.ok || admitted.code === "TASK_SURFACE_UNREACHABLE")
          ) {
            settle(threadId, "failed_before_submit");
            admitted = notSubmitted;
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
    close: () =>
      (closing ??= new Promise<void>((resolve) => {
        allEnded = resolve;
        if (unended.size === 0) resolve();
      })),
  };
}
