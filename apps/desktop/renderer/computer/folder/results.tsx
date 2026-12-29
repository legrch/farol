import { workspaceEditRefusalMessage } from "./delivery";
import { SETTINGS_UNUSABLE } from "../settings/refusals";
import { engineDown } from "../../../ipc/shell/runtime";
import type { Intent } from "../../contract/intent";
import { intention } from "../../command/dispatch/intents";
import { Group } from "../../kit/group";
import { type PageProps } from "../../command/dispatch/actions";

export function WorkspaceEditResults({
  snapshot,
  settings,
  facade,
}: Omit<PageProps, "actions">) {
  const applyPrefix = intention("computer.apply-workspace-edit");
  const operations = new Set<string>();
  if (settings.computer.pendingEdit)
    operations.add(settings.computer.pendingEdit.operationId);
  if (snapshot.workspaceEditDelivery)
    operations.add(snapshot.workspaceEditDelivery);
  const unsettled = (intent: Intent | undefined) =>
    intent?.state === "pending" || intent?.state === "unknown";
  const stateLabel = (intent: Intent | undefined) =>
    !intent
      ? "Not observed in this window"
      : intent.state === "unknown"
        ? "Outcome unknown"
        : intent.state === "pending"
          ? "Checking…"
          : intent.state === "refused"
            ? "Refused"
            : "Confirmed";
  // Reading a result and recording it both need the engine.
  const down = engineDown(snapshot.engine);
  return [...operations].map((operationId) => {
    const applied = snapshot.intents[`${applyPrefix}${operationId}`];
    const observation = snapshot.intents[`observe:${operationId}`];
    const acknowledgement = snapshot.intents[`ack:${operationId}`];
    const awaitingDelivery = snapshot.workspaceEditDelivery === operationId;
    const explanation =
      observation?.state === "refused" &&
      observation.code === "SETTINGS_UNAVAILABLE"
        ? SETTINGS_UNUSABLE
        : workspaceEditRefusalMessage(observation?.code ?? applied?.code ?? "");
    return (
      <Group title="Workspace edit result" key={operationId}>
        <p className="description">
          Operation: <code>{operationId}</code>
        </p>
        <p role="status">
          Edit submission: {stateLabel(applied)}.
          {applied?.code && (
            <>
              {" "}
              <code>{applied.code}</code>
            </>
          )}
        </p>
        {observation && (
          <p role="status">
            Observation: {stateLabel(observation)}.{" "}
            {observation.code && <code>{observation.code}</code>}
          </p>
        )}
        {explanation && <p className="description">{explanation}</p>}
        {acknowledgement && (
          <p role="status">
            Result acknowledgement: {stateLabel(acknowledgement)}.
            {acknowledgement.code && (
              <>
                {" "}
                <code>{acknowledgement.code}</code>
              </>
            )}
            {acknowledgement.state === "unknown" &&
              " Do not repeat acknowledgement; delivery is unconfirmed."}
            {acknowledgement.state === "applied" &&
              " Delivery recorded. This does not change the edit outcome."}
          </p>
        )}
        {!down &&
          settings.computer.pendingEdit?.operationId === operationId && (
            <>
              <p className="description">
                {settings.computer.workspaces.some(
                  (workspace) =>
                    workspace.workspaceId ===
                    settings.computer.pendingEdit!.workspaceId,
                )
                  ? "Observe this existing edit to retrieve its result without repeating the edit."
                  : "The folder of this edit was removed. Observe the edit to see what Farol recorded."}
              </p>
              <button
                type="button"
                className="subtle"
                disabled={
                  snapshot.status !== "current" ||
                  unsettled(observation) ||
                  acknowledgement?.state === "pending"
                }
                onClick={() => {
                  const current = facade.getSnapshot();
                  if (
                    current.status === "current" &&
                    current.configuration?.status === "ready" &&
                    current.configuration.settings.computer.pendingEdit
                      ?.operationId === operationId &&
                    !unsettled(current.intents[`observe:${operationId}`]) &&
                    current.intents[`ack:${operationId}`]?.state !== "pending"
                  )
                    void facade.observeWorkspaceEdit(operationId);
                }}
              >
                Observe existing edit
              </button>
            </>
          )}
        {!down && awaitingDelivery && (
          <>
            <p className="description">
              Review the result above, then record its delivery before preparing
              another edit.
            </p>
            <button
              type="button"
              className="subtle"
              disabled={
                snapshot.status !== "current" ||
                observation?.state === "pending" ||
                unsettled(acknowledgement)
              }
              onClick={() => {
                const current = facade.getSnapshot();
                if (
                  current.status === "current" &&
                  current.workspaceEditDelivery === operationId &&
                  current.intents[`observe:${operationId}`]?.state !==
                    "pending" &&
                  !unsettled(current.intents[`ack:${operationId}`])
                )
                  void facade.acknowledgeWorkspaceEdit(operationId);
              }}
            >
              Record result delivery
            </button>
          </>
        )}
      </Group>
    );
  });
}
