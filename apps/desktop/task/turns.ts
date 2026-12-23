import type {
  RouteBTaskSurfaces,
  RouteBSurfaceAdmission,
} from "../runtime/route";
import type { TaskOwner, TaskRef } from "./owner";

// The lifecycle of the turns Farol itself submits for a Codex host thread
// (Route B): each is put in flight and ended through the task owner, named by
// the task route's page-turn epoch. What a turn's end and a Cancel of it may
// write is the owner's rule (`modules/task/domain/registry/turn.go`).

export type TurnLifecyclePorts = Readonly<{
  // The route's own admission of a thread's turn.
  surfaceFor: (threadId: string) => Promise<RouteBSurfaceAdmission>;
  // Puts an admitted turn in flight and ends it.
  owner: Pick<TaskOwner, "ref" | "launch" | "settle">;
  // The page-turn epoch the thread's latest admission took; null before any.
  // Every admission of a turn advanced its route's counter, so a turn is known
  // by it from the moment of its admission, also once the route is disposed.
  epoch: (taskId: string) => number | null;
  // The thread's admission and its turn are over, so that epoch has no more use.
  ended: (taskId: string) => void;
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
    ports.ended(threadId);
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
    // The owner surfaces its own failed save, and the turn has ended either
    // way, so the answer changes nothing here.
    void ports.owner.settle(
      task,
      turn?.epoch ?? ports.epoch(threadId) ?? 0,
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
        // Of the task the turn is for; a thread's first admits it.
        const held = ports.owner.ref(threadId);
        try {
          admitted = await ports.surfaceFor(threadId);
          if (!admitted.ok) ports.endAdmission(threadId);
          else if (
            !(await launch(threadId, held ?? ports.owner.ref(threadId)))
          ) {
            settle(threadId, "failed_before_submit");
            admitted = notSubmitted;
          }
          // A first turn whose surface would not open was saved as running,
          // and Quit may have begun during this admission: the turn is never
          // submitted, so it is ended now. Until then an idle page leaves the
          // task running.
          if (!admitted.ok && admitted.code === "TASK_SURFACE_UNREACHABLE") {
            settle(threadId, "failed_before_submit");
          } else if (closing && admitted.ok) {
            settle(threadId, "failed_before_submit");
          }
          return closing &&
            (admitted.ok || admitted.code === "TASK_SURFACE_UNREACHABLE")
            ? notSubmitted
            : admitted;
        } catch (error) {
          // So is a first turn whose admission threw after it saved the task.
          if (!held && ports.owner.ref(threadId)) {
            settle(threadId, "failed_before_submit");
          }
          throw error;
        } finally {
          if (closing || !admitted?.ok) end(threadId);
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
