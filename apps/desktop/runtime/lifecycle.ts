import type {
  RouteBConversationSurface,
  RouteBSurfaceAdmission,
  RouteBTaskAdmission,
  RouteBTaskClaim,
} from "./route";
import type { RegistryAnswer } from "../task/owner";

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
      code:
        | "TASK_OPERATION_IN_PROGRESS"
        | "TASK_NOT_FOUND"
        | "TASK_STATE_UNAVAILABLE"
        // The removal may be saved; private state is kept.
        | "TASK_OUTCOME_UNKNOWN";
    }>;

// What the lifecycle needs from the product. The task registry, the task
// routes and the private stores stay where they are; the lifecycle only fixes
// the order in which they are consulted and the states that exclude each
// other.
export type RouteBTaskLifecyclePorts = Readonly<{
  // True while the Route B runtime is preparing, admitting, running or
  // summarizing a turn of the task's thread, so its private context is in use.
  owns(taskId: string): boolean;
  // The tasks were opened. Until then a task that is not held may still be on
  // disk, so nothing of a thread is taken for a closed one's residue.
  writable(): boolean;
  existingSurface(taskId: string): RouteBConversationSurface | null;
  // Admits a claimed turn on the task's existing route: the route is Route B
  // from here, a restored route included, and its page-turn epoch advances,
  // under the turn's number, before any effect of the turn on a page.
  beginTurn(taskId: string, epoch: number | undefined): void;
  // The route stops waiting for the turn `beginTurn` or `openTask` advanced it
  // for.
  endTurn(taskId: string): void;
  // True while the task is in the live registry, whether or not its route
  // exists yet; a thread that is not a live task starts from nothing.
  liveTask(taskId: string): boolean;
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
  close(taskId: string): Promise<TaskCloseResult>;
  closing(taskId: string): boolean;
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
 * won ownership enters its closing state before its first await, so a turn
 * arriving meanwhile is refused before submission instead of running on the
 * surface the close is about to dispose. A task closes as soon as its thread
 * is idle; retained context never locks it. A thread that is not a live task
 * starts only on a clean private context: the residue of a closed task whose
 * deletion failed is removed before admission, or the admission is refused.
 */
export function createRouteBTaskLifecycle(
  ports: RouteBTaskLifecyclePorts,
): RouteBTaskLifecycle {
  const closing = new Set<string>();
  // The turn's page, told when the turn is over; one that did not open is over.
  const opening = (
    threadId: string,
    opened: RouteBSurfaceAdmission,
  ): RouteBSurfaceAdmission => {
    if (opened.ok) return { ...opened, ended: () => ports.endTurn(threadId) };
    ports.endTurn(threadId);
    return opened;
  };
  // The checks of a thread's first turn, under the mutation it holds.
  const refusedThread = async (threadId: string): Promise<string | null> => {
    if (!ports.admissionReady()) return "CHATGPT_CONNECTION_NOT_VERIFIED";
    if (threadId.length < 1 || threadId.length > 120) {
      return "TASK_IDENTITY_INVALID";
    }
    if (ports.liveTask(threadId)) return null;
    // A thread that is not a live task may only start on a clean private
    // state. The residue of a closed task whose removal failed — its Agent
    // input, its private context — is removed first; while it cannot be,
    // admission is refused rather than attached to the state the owner closed.
    try {
      await ports.removeAgentInput(threadId);
    } catch {
      return "TASK_CONTEXT_RESIDUE";
    }
    return (await ports.deleteContext(threadId)) === "failed"
      ? "TASK_CONTEXT_RESIDUE"
      : null;
  };
  return {
    closing: (taskId) => closing.has(taskId),
    admit: async (threadId) => {
      if (closing.has(threadId)) return { ok: false, code: "TASK_CLOSING" };
      if (!ports.writable()) {
        return { ok: false, code: "TASK_STATE_UNAVAILABLE" };
      }
      const existing = ports.existingSurface(threadId);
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
      const held = ports.holdMutations();
      if (!held) return { ok: false, code: "TASK_ROUTE_BUSY" };
      let code: string | null;
      try {
        code = await refusedThread(threadId);
      } catch (error) {
        held.release();
        throw error;
      }
      if (code !== null) {
        held.release();
        return { ok: false, code };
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
        release: () => held.release(),
      };
    },
    close: async (taskId) => {
      // A turn, summary or held initial request of this task's thread is
      // using its private context right now, or another close is under way.
      if (closing.has(taskId) || ports.owns(taskId)) {
        return { ok: false, code: "TASK_OPERATION_IN_PROGRESS" };
      }
      closing.add(taskId);
      try {
        const removed = await ports.removeTask(taskId);
        if (removed.status !== "done") {
          return {
            ok: false,
            code:
              removed.status === "unknown"
                ? "TASK_OUTCOME_UNKNOWN"
                : removed.code === "TASK_NOT_FOUND"
                  ? "TASK_NOT_FOUND"
                  : "TASK_STATE_UNAVAILABLE",
          };
        }
        // Only once the removal is saved is private state removed: a removal
        // or deletion that fails then leaves private state of a task that is
        // already gone, never a live task without its Agent input or its
        // context. A close that did not save keeps the whole task.
        let agentInput: AgentInputRemoval;
        try {
          await ports.removeAgentInput(taskId);
          agentInput = "removed";
        } catch {
          agentInput = "failed";
        }
        const contextDeletion = await ports.deleteContext(taskId);
        ports.disposeRoute(taskId);
        return { ok: true, contextDeletion, agentInput };
      } finally {
        closing.delete(taskId);
      }
    },
  };
}
