// Opening one of Farol's tasks from the list: it is shown, then made the active
// one, each only while the latest snapshot still holds that very turn.
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";

export type Listed = Readonly<
  Pick<
    WindowSnapshot["tasks"]["tasks"][number],
    "taskId" | "sessionId" | "turnId"
  >
>;

export type ActivatePort = Pick<
  RendererFacade,
  "getSnapshot" | "navigate" | "task"
>;

function stillListed(snapshot: WindowSnapshot, listed: Listed) {
  const found = snapshot.tasks.tasks.find(
    (item) =>
      item.taskId === listed.taskId &&
      item.sessionId === listed.sessionId &&
      item.turnId === listed.turnId,
  );
  return snapshot.status !== "current" ||
    snapshot.runtime !== "ready" ||
    !found?.agent ||
    found.agent.observation === "unavailable"
    ? null
    : found;
}

export function activateTask(port: ActivatePort, listed: Listed): void {
  const current = stillListed(port.getSnapshot(), listed);
  if (!current) return;
  port.navigate({ area: "chatgpt", taskId: current.taskId });
  const activation = stillListed(port.getSnapshot(), current);
  if (!activation) return;
  void port.task(
    { kind: "task.activate", taskId: activation.taskId },
    `activate:${activation.taskId}`,
  );
}
