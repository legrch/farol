import { workspaceEditToAcknowledge } from "./delivery";
import type { Change } from "../../kit/change";
import type { Answer, Begin, Command } from "../../kit/steps";

function delivered(
  command: Command<"computer.observe-workspace-edit">,
  { outcome, latest }: Answer,
): Change | null {
  const delivery = workspaceEditToAcknowledge(command, outcome);
  return delivery && latest ? { workspaceEditDelivery: delivery } : null;
}

export const observeEdit: Begin<Command<"computer.observe-workspace-edit">> = (
  command,
) => ({
  deliver: (answer) => delivered(command, answer),
});

export const acknowledgeEdit: Begin<Command<"computer.ack-workspace-edit">> = ({
  operationId,
}) => ({
  deliver: ({ outcome, before, now }) =>
    outcome.kind === "applied" && before.workspaceEditDelivery === operationId
      ? { deliveredEdits: [...(now.deliveredEdits ?? []), operationId] }
      : null,
});
