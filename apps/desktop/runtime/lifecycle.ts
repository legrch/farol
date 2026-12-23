import type {
  RouteBConversationSurface,
  RouteBSurfaceAdmission,
  RouteBTaskAdmission,
  RouteBTaskClaim,
} from "./route";
import { taskSteps, type RegistryAnswer, type TaskOwner } from "../task/owner";

export type TaskContextDeletion = "deleted" | "failed" | "none";
export type AgentInputRemoval = "removed" | "failed";

// A close either did not happen, or it happened and reports what became of
// the private state it then removed: a deletion that failed is named, never
// folded into an unqualified success.
export type TaskCloseResult =
  | Readonly<{
      ok: true;
      contextDeletion: TaskContextDeletion;
      agentInput: AgentInputRemoval;
    }>
  | Readonly<{
      ok: false;
      code: TaskCloseRefusal;
    }>;

export type TaskCloseRefusal =
  | "TASK_OPERATION_IN_PROGRESS"
  | "TASKS_UNAVAILABLE"
  | "TASK_NOT_FOUND"
  | "TASK_STATE_UNAVAILABLE"
  | "AGENT_ALREADY_RUNNING"
  // The removal may be saved; private state is kept.
  | "TASK_OUTCOME_UNKNOWN";

// What a task command knows of the desktop as it asks for a close.
export type TaskCloseFacts = Readonly<{
  closed: boolean;
  demo: boolean;
  pending: boolean;
  writable: boolean;
}>;

// What the lifecycle needs from the product. The task registry, the task
// routes and the private stores stay where they are. Go says what is refused
// and names the steps in their order; the lifecycle takes them and holds the
// states that exclude each other.
export type RouteBTaskLifecyclePorts = Readonly<{
  // True while the Route B runtime is preparing, admitting, running or
  // summarizing a turn of the task's thread, so its private context is in use.
  owns(taskId: string): boolean;
  // The tasks were opened. Until then a task that is not held may still be on
  // disk, so nothing of a thread is taken for a closed one's residue.
  writable(): boolean;
  existingSurface(taskId: string): RouteBConversationSurface | null;
  // The registry as the desktop holds it has a task of this identity.
  holdsTask(taskId: string): boolean;
  // Admits a claimed turn on the task's existing route: the route is Route B
  // from here, a restored route included, and its page-turn epoch advances,
  // under the turn's number, before any effect of the turn on a page.
  beginTurn(taskId: string, epoch: number | undefined): void;
  // The route stops waiting for the turn `beginTurn` or `openTask` advanced it
  // for.
  endTurn(taskId: string): void;
  // Go's judgement of a close and of a thread's turn.
  steps: TaskOwner["steps"];
  // The process's one task mutation, or null while another holds it.
  holdMutations(): Readonly<{ release: () => void }> | null;
  admissionReady(): boolean;
  // A thread's first turn: the claim admitted its task, so its route is made
  // and its surface opened.
  openTask(
    threadId: string,
    claim: RouteBTaskClaim,
  ): Promise<RouteBSurfaceAdmission>;
  removeAgentInput(taskId: string): Promise<void>;
  // Removes the task and saves that; anything but `done` keeps it.
  removeTask(taskId: string): Promise<RegistryAnswer<null>>;
  deleteContext(taskId: string): Promise<TaskContextDeletion>;
  disposeRoute(taskId: string): void;
}>;

export type RouteBTaskLifecycle = Readonly<{
  admit(threadId: string): Promise<RouteBTaskAdmission>;
  // `admitted` is called once, before the first step of a close that goes on.
  close(
    taskId: string,
    desktop: TaskCloseFacts,
    admitted?: () => void,
  ): Promise<TaskCloseResult>;
  closing(taskId: string): boolean;
  // Null with no close of the task under way; else whether it goes on, answered
  // once Go has judged it.
  closeUnderWay(taskId: string): Promise<boolean> | null;
}>;

/**
 * A Codex host thread runs in the Farol task with the same identity, the
 * identity continuity binds its checkpoints to. The first turn of a thread
 * admits that task under the same gates and capacity as a new Browser task;
 * later turns reuse its ChatGPT conversation. Closing that task removes it,
 * its private context and its conversation surface, in that order.
 *
 * Admission and close exclude each other. A close is refused while the Route
 * B runtime owns the task's thread, which it does continuously from a turn's
 * preparation through its durable admission to its run; and a close that has
 * won ownership enters its closing state before its first await, so a request
 * arriving meanwhile waits at its start for the judgement (`closeUnderWay`)
 * and, where the close goes on, is refused before anything is prepared or held
 * for it, instead of running later on what the close removes. A task closes as
 * soon as its thread is idle; retained context never locks it.
 */
export function createRouteBTaskLifecycle(
  ports: RouteBTaskLifecyclePorts,
): RouteBTaskLifecycle {
  const closing = new Set<string>();
  // The closes Go is still judging, each answering whether it goes on.
  const judging = new Map<string, Promise<boolean>>();
  // The turn's page, told when the turn is over; one that did not open is over.
  const opening = (
    threadId: string,
    opened: RouteBSurfaceAdmission,
  ): RouteBSurfaceAdmission => {
    if (opened.ok) return { ...opened, ended: () => ports.endTurn(threadId) };
    ports.endTurn(threadId);
    return opened;
  };
  // The steps before a first turn's page; the code of the one whose end is not
  // proven, at which the turn stops.
  const cleared = async (
    threadId: string,
    steps: readonly string[],
  ): Promise<string | null> => {
    for (const step of steps) {
      if (step === "input") {
        try {
          await ports.removeAgentInput(threadId);
        } catch {
          return "TASK_CONTEXT_RESIDUE";
        }
      }
      if (
        step === "context" &&
        (await ports.deleteContext(threadId)) === "failed"
      ) {
        return "TASK_CONTEXT_RESIDUE";
      }
    }
    return null;
  };
  return {
    closing: (taskId) => closing.has(taskId),
    closeUnderWay: (taskId) =>
      judging.get(taskId) ??
      (closing.has(taskId) ? Promise.resolve(true) : null),
    admit: async (threadId) => {
      const existing = ports.existingSurface(threadId);
      // A thread whose page is open changes no task, and claims nothing.
      const held = existing ? null : ports.holdMutations();
      let code: string | null;
      try {
        const judged = await taskSteps(ports, {
          command: "thread",
          task: threadId,
          closing: closing.has(threadId),
          writable: ports.writable(),
          surface: existing !== null,
          pending: existing === null && held === null,
          ready: ports.admissionReady(),
        });
        // Whatever was judged, nothing private is cleared under an open page,
        // without the mutation or of a task that is held.
        const clearing =
          judged.ok &&
          (judged.steps.includes("input") || judged.steps.includes("context"));
        if (clearing && (held === null || ports.holdsTask(threadId))) {
          code = "TASK_STATE_UNAVAILABLE";
        } else {
          code = judged.ok
            ? await cleared(threadId, judged.steps)
            : judged.code;
        }
      } catch (error) {
        held?.release();
        throw error;
      }
      if (code !== null) {
        held?.release();
        return { ok: false, code };
      }
      if (existing) {
        return {
          ok: true,
          open: async (claim) => {
            // The epoch advances once the turn has its number and before its
            // page is asked: a Cancel that started before this has another one.
            ports.beginTurn(threadId, claim.epoch);
            return opening(threadId, { ok: true, surface: existing });
          },
          release: () => undefined,
        };
      }
      return {
        ok: true,
        open: async (claim) => {
          try {
            return opening(threadId, await ports.openTask(threadId, claim));
          } catch (error) {
            // The epoch may have advanced: the route must not wait for a turn
            // whose page will not open.
            ports.endTurn(threadId);
            throw error;
          }
        },
        release: () => held?.release(),
      };
    },
    close: async (taskId, desktop, admitted) => {
      // A turn, summary or held initial request of this task's thread is
      // using its private context right now, or another close is under way.
      const busy = closing.has(taskId) || ports.owns(taskId);
      if (!busy) closing.add(taskId);
      try {
        const asked = taskSteps(ports, {
          ...desktop,
          command: "close",
          task: taskId,
          busy,
        });
        if (!busy) {
          judging.set(
            taskId,
            asked.then(
              (judged) => judged.ok,
              () => false,
            ),
          );
        }
        const judged = await asked;
        if (!busy) judging.delete(taskId);
        if (!judged.ok) {
          return { ok: false, code: judged.code as TaskCloseRefusal };
        }
        admitted?.();
        let agentInput: AgentInputRemoval = "removed";
        let contextDeletion: TaskContextDeletion = "none";
        let removed = false;
        for (const step of judged.steps) {
          // Nothing private goes before the task itself is proven removed.
          if (step !== "remove" && !removed) {
            return { ok: false, code: "TASK_STATE_UNAVAILABLE" };
          }
          if (step === "remove") {
            const answer = await ports.removeTask(taskId);
            // A removal that is not proven stops the close here: the task and
            // its private state stay.
            if (answer.status !== "done") {
              return {
                ok: false,
                code:
                  answer.status === "unknown"
                    ? "TASK_OUTCOME_UNKNOWN"
                    : answer.code === "TASK_NOT_FOUND"
                      ? "TASK_NOT_FOUND"
                      : "TASK_STATE_UNAVAILABLE",
              };
            }
            removed = true;
          }
          // What fails from here on leaves private state of a task that is
          // already gone, and is named.
          if (step === "input") {
            try {
              await ports.removeAgentInput(taskId);
            } catch {
              agentInput = "failed";
            }
          }
          if (step === "context") {
            contextDeletion = await ports.deleteContext(taskId);
          }
          if (step === "route") ports.disposeRoute(taskId);
        }
        return { ok: true, contextDeletion, agentInput };
      } finally {
        if (!busy) {
          closing.delete(taskId);
          judging.delete(taskId);
        }
      }
    },
  };
}
