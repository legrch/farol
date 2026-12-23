import type {
  ProductTask,
  ProductTaskAgent,
} from "../../../src/modules/chat/contract/product-task";
import { tasksOf, type TaskOwner } from "./owner";

// What a task that an earlier version gave a Codex Agent still means. Nothing
// here runs an Agent. A task that still names a running one cannot learn how it
// ended, so it is recorded as an unknown outcome, which is what lets the owner
// close it. A finished result that was never taken stays as it is, and so does
// everything that version stored about the assignment.

export type AgentRecordPorts = Readonly<{
  owner: Pick<TaskOwner, "state" | "observe">;
  publishTasksState: () => void;
}>;

// The summary keeps what says which assignment it was and where it ran.
function unknownAgent(agent: ProductTaskAgent): ProductTaskAgent {
  return {
    ...(agent.assignmentBindingSha256
      ? { assignmentBindingSha256: agent.assignmentBindingSha256 }
      : {}),
    phase: "outcome_unknown",
    workspaceId: agent.workspaceId,
    parentDelivery: "not_applicable",
    workspaceEnforcement: "not_applicable",
    resultAvailable: false,
  };
}

export function createAgentRecords(ports: AgentRecordPorts) {
  const { owner, publishTasksState } = ports;

  // A record that was not kept leaves the task as it was: still running, still
  // refused a close, and recorded again by the next Cancel or start.
  async function recordAgentUnknown(task: ProductTask): Promise<void> {
    if (!task.agent) return;
    try {
      const written = await owner.observe(
        { taskId: task.taskId, turnId: task.turnId },
        { agent: unknownAgent(task.agent) },
      );
      if (written.status === "done") publishTasksState();
    } catch {
      // Nothing to add to what the owner already shows.
    }
  }

  // At start. Go restores whatever the file holds, so there can be several;
  // each is recorded in turn, and one that was not kept stops none.
  async function recoverAgentRecord(): Promise<void> {
    for (const task of tasksOf(owner).tasks) {
      if (task.agent?.phase === "running") await recordAgentUnknown(task);
    }
  }

  // A task that still owes an Agent's result holds off what would change the
  // folders, the host or the connection under it.
  function agentResultOwed(): boolean {
    return tasksOf(owner).tasks.some(
      (task) =>
        task.agent?.phase === "running" ||
        (task.agent?.phase === "completed" &&
          task.agent.parentDelivery !== "acknowledged"),
    );
  }

  return { recordAgentUnknown, recoverAgentRecord, agentResultOwed };
}
