// A Full check refused over an earlier task's unread result: reading it and
// saying so is the owner's one step.
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";

/** Whether the earlier result is cleared. */
export async function clearEarlierResult(
  facade: Pick<RendererFacade, "configure">,
): Promise<boolean> {
  try {
    const read = await facade.configure(
      { kind: "chatgpt.recover-task-result" },
      `chat-task:recover:${crypto.randomUUID()}`,
    );
    if (read.state === "applied" && read.retainedTask) {
      const acknowledged = await facade.configure(
        {
          kind: "chatgpt.ack-task-result",
          operationId: read.retainedTask,
        },
        `chat-task:ack:${read.retainedTask}`,
      );
      return acknowledged.state === "applied";
    }
  } catch {
    // Neither call is repeated by itself.
  }
  return false;
}
