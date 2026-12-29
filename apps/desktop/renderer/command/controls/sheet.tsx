import { useActions } from "../dispatch/owner";
import { useSettingsFeedback, useSetupIntents } from "../feedback/feedback";
import { actionFeedback } from "../feedback/words";
import { intention } from "../dispatch/intents";
import { Command } from "./button";
import { type Actions, type SettingsProps } from "../dispatch/actions";
import { WorkspaceEditResults } from "../../computer/folder/results";
import { unresolvedActions } from "./unresolved";
import { engineDown } from "../../../ipc/shell/runtime";

/** The sheet over any page: it sends what it offers by itself. */
export function UnresolvedSheet({ snapshot, facade }: SettingsProps) {
  const { actions } = useActions(snapshot, facade);
  return (
    <UnresolvedActionsContent
      snapshot={snapshot}
      facade={facade}
      actions={actions}
    />
  );
}

export function UnresolvedActionsContent({
  snapshot,
  facade,
  actions,
}: SettingsProps & { actions: Actions }) {
  const retained = useSetupIntents(facade, snapshot);
  const feedback = useSettingsFeedback(facade);
  const rows = unresolvedActions(snapshot, retained);
  const settings =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings
      : null;
  // The export is no row here: what became of it is said under its button.
  const exported = snapshot.intents[intention("support.export")];
  return (
    <>
      {rows.length === 0 ? (
        <p role="status">No unresolved actions.</p>
      ) : (
        <ul aria-label="Unresolved operations">
          {rows.map((row) => (
            <li key={row.id}>
              <h3>{row.label}</h3>
              {row.id === "update-recovery" &&
                snapshot.environment === "preview" && (
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => facade.overlay("update-recovery")}
                  >
                    Review recovery options
                  </button>
                )}
              <p>
                {row.state === "pending" ? "Pending" : "Outcome unknown"}.{" "}
                {row.cause}
              </p>
              <p className="description">
                <code>{row.id}</code>
                {row.code ? (
                  <>
                    {" "}
                    · <code>{row.code}</code>
                  </>
                ) : null}
              </p>
              {Object.values(feedback.pages)
                .filter((entry) => entry?.result?.id === row.id)
                .map(
                  (entry) =>
                    entry && (
                      <button
                        key={row.id}
                        type="button"
                        className="text-button"
                        onClick={() => {
                          facade.overlay("none");
                          facade.navigate(
                            entry.origin.area === "setup"
                              ? {
                                  area: "setup",
                                  setupStep:
                                    entry.origin.setupStep ?? "overview",
                                }
                              : { area: "settings", page: entry.origin.page },
                          );
                        }}
                      >
                        Return to{" "}
                        {entry.origin.area === "setup" ? "Setup" : "Settings"}
                      </button>
                    ),
                )}
              {snapshot.intents[row.id]?.connectorAttempt && (
                <p className="description">
                  Original connection operation:{" "}
                  <code>
                    {snapshot.intents[row.id]!.connectorAttempt!.operationId}
                  </code>
                </p>
              )}
            </li>
          ))}
        </ul>
      )}
      {settings && (
        <WorkspaceEditResults
          snapshot={snapshot}
          facade={facade}
          settings={settings}
        />
      )}
      {!engineDown(snapshot.engine) && (
        <>
          <button
            type="button"
            className="subtle"
            onClick={() => void actions.refresh()}
          >
            Refresh status
          </button>
          <p className="description">
            Refresh checks the status of existing workspace edits and folder
            access changes. Refreshing cannot prove that an unknown action did
            not run.
          </p>
        </>
      )}
      <Command actions={actions} command={{ kind: "support.export" }}>
        Save support file…
      </Command>
      {(exported?.supportFile ||
        exported?.state === "unknown" ||
        (exported?.state === "refused" && !exported.cancelled)) && (
        <p role="status">{actionFeedback(exported)}</p>
      )}
    </>
  );
}
