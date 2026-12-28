// The owner's two steps after a guarded edit whose result was not delivered:
// look at its outcome, then record that it was seen. Neither repeats the edit.
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import { refused } from "../../kit/intent";

type Port = Pick<RendererFacade, "configure" | "getSnapshot">;

export function observeDelivery(
  port: Port,
  operationId: string,
): Promise<Intent> {
  return port.configure(
    { kind: "computer.observe-workspace-edit", operationId },
    `observe:${operationId}`,
  );
}

export function acknowledgeDelivery(
  port: Port,
  operationId: string,
): Promise<Intent> {
  const intention = `ack:${operationId}`;
  if (operationId !== port.getSnapshot().workspaceEditDelivery)
    return Promise.resolve(refused(intention, "EXACT_DELIVERED_EDIT_REQUIRED"));
  return port.configure(
    { kind: "computer.ack-workspace-edit", operationId },
    intention,
  );
}
