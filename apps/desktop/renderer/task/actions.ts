// The commands of one chat: which may be sent, and which reply the window did
// not record is still shown.
import { useState } from "react";
import type { RendererFacade } from "../contract/facade";
import type { Intent } from "../contract/intent";
import type { WindowSnapshot } from "../contract/snapshot";
import type { ProductTaskCommand } from "../../ipc/task/task";

/** Nothing is sent from an old window, or over a result that is not settled. */
export function sendable(
  status: WindowSnapshot["status"],
  result: Intent | undefined,
): boolean {
  return (
    status === "current" &&
    result?.state !== "pending" &&
    result?.state !== "unknown"
  );
}

export function useTaskActions(
  facade: RendererFacade,
  snapshot: WindowSnapshot,
  taskId: string,
) {
  const [returned, setReturned] = useState<
    Record<string, { result: Intent; retained: Intent | undefined }>
  >({});
  const resultFor = (id: string) => {
    const current = snapshot.intents[id];
    const local = returned[id];
    return local && local.retained === current ? local.result : current;
  };
  const disabled = (action: string) =>
    !sendable(snapshot.status, resultFor(`${action}:${taskId}`));
  const run = (command: ProductTaskCommand, action: string) => {
    const id = `${action}:${taskId}`;
    const latest = facade.getSnapshot();
    if (!sendable(latest.status, latest.intents[id])) return;
    void facade.task(command, id).then((result) => {
      const retained = facade.getSnapshot().intents[id];
      // Immediate validation refusals need not enter the controller map. A
      // late reply must never replace another dispatch's retained result.
      if (retained === result || retained === latest.intents[id])
        setReturned((previous) => ({
          ...previous,
          [id]: { result, retained },
        }));
    });
  };
  return { resultFor, disabled, run };
}
