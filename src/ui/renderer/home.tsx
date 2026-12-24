import { useEffect, useState } from "react";
import { commandAllowed, refusalAnswered } from "./command-eligibility";
import { computerSetup } from "./computer-setup";
import { connectionPresentation } from "../../../apps/desktop/renderer/connection-presentation";
import { setupChecklist } from "./setup-navigation";
import { connectorVerificationInFlight, setupStepCheck } from "./setup-gate";
import { useSetupIntents, retainedSetupIntents } from "./settings";
import { unresolvedActions } from "../../../apps/desktop/renderer/actions";
import {
  activityCategory,
  activityGroups,
  activityGroupResult,
} from "../../../apps/desktop/renderer/activity-presentation";
import { connectorWorkspaceSelection } from "../../pkg/product-settings/choice";
import { selectedConnectorApp } from "../../pkg/product-settings/connector-app-selection";
import type { RendererFacade, WindowSnapshot } from "./contract";

type Props = { snapshot: WindowSnapshot; facade: RendererFacade };

function ConnectionProgress({
  title,
  detail,
  appChecking,
  checking,
  waits,
  facade,
}: {
  title: string;
  detail: string;
  appChecking: boolean;
  checking: boolean;
  /** Farol waits by itself, for as long as ten minutes: nothing is late. */
  waits: boolean;
  facade: RendererFacade;
}) {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    if (waits) return;
    const timer = setTimeout(() => setSlow(true), 30_000);
    return () => clearTimeout(timer);
  }, [waits]);
  const displayedTitle = slow ? "Taking longer than expected" : title;
  return (
    <section
      className="home-status-card home-connection-progress"
      role="status"
      aria-live="polite"
      aria-busy="true"
      aria-label={displayedTitle}
    >
      <span className="home-progress-spinner" aria-hidden="true" />
      <div>
        <h2>{displayedTitle}</h2>
        <p>
          {slow
            ? "The current check is still in progress. Your setup remains saved."
            : detail}
        </p>
      </div>
      {appChecking ? (
        <button
          onClick={() => facade.navigate({ area: "chatgpt", taskId: "" })}
        >
          View check
        </button>
      ) : checking ? (
        <button disabled>Checking…</button>
      ) : null}
    </section>
  );
}
const stepLabels = {
  signin: "Sign in to ChatGPT",
  folders: "Choose workspaces",
  connection: "Connect this Mac",
  attachment: "Add Farol to ChatGPT and test it",
};
function checkedTime(snapshot: WindowSnapshot) {
  const at =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings.connectors.secureMcp.runtime?.observedAt
      : undefined;
  const date = at ? new Date(at) : null;
  return date && Number.isFinite(date.getTime())
    ? date.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })
    : "time unavailable";
}
function previousAppCheck(
  snapshot: WindowSnapshot,
): { when: string; currentSettings: boolean } | null {
  if (snapshot.configuration?.status !== "ready") return null;
  const settings = snapshot.configuration.settings;
  const connector = settings.connectors.secureMcp;
  const previous = connector.lastVerifiedAttachment;
  if (!previous) return null;
  const at = new Date(previous.verifiedAt);
  if (!Number.isFinite(at.getTime())) return null;
  return {
    when: at.toLocaleString(),
    currentSettings:
      previous.tunnelId === connector.tunnelId &&
      previous.connectorGeneration === connector.generation &&
      previous.computerGeneration === settings.computer.generation &&
      previous.workspaceId === connectorWorkspaceSelection(settings) &&
      selectedConnectorApp(connector) !== null,
  };
}
function taskStatus(task: WindowSnapshot["tasks"]["tasks"][number]) {
  if (task.agent?.observation === "unavailable") return "Status unavailable";
  if (task.context?.phase === "outcome_unknown") return "Result unconfirmed";
  if (task.context?.phase === "blocked") return "Needs attention";
  return eventState(task.agent?.phase ?? task.lifecycle);
}
function eventState(phase: string | null) {
  if (phase === "completed" || phase === "done") return "Done";
  if (phase === "outcome_unknown") return "Result unconfirmed";
  if (phase === "running") return "Working";
  if (phase === "pending") return "Pending";
  if (phase === "refused") return "Refused";
  if (phase === "failed") return "Failed";
  if (phase === "cancelled") return "Interrupted";
  return "Recorded";
}
/** A read-only landing page with explicit local diagnostics on demand. */
export function Home({ snapshot, facade }: Props) {
  const local = useSetupIntents(facade, snapshot);
  const checklist = setupChecklist(snapshot, false, local);
  const computer = computerSetup(snapshot);
  const connection = connectionPresentation(snapshot, local);
  const first = checklist.entries.find(
    (entry) =>
      entry.liveState !== "verified" &&
      !(
        checklist.completed &&
        computer.localConnectionCurrent &&
        entry.step === "attachment"
      ),
  );
  const working =
    !snapshot.independentSession &&
    snapshot.configuration?.status === "ready" &&
    snapshot.configuration.settings.setup.journey.dismissed &&
    (checklist.ready || (computer.localConnectionCurrent && !first));
  // A workspace step that needs attention is a workspace problem, not a
  // connection problem, unless the transport itself needs attention.
  const foldersRefused =
    setupStepCheck(snapshot, "folders", false, local).state === "refused";
  const workspaceFocus =
    !connection.transportNeedsAttention &&
    (connection.connected || foldersRefused);
  const [checking, setChecking] = useState(false);
  const [checkResult, setCheckResult] = useState<string | null>(null);
  const unresolved = unresolvedActions(snapshot, local).filter(
    (action) => !action.inProgress,
  );
  const actionable = unresolved.filter(
    (action) => !action.id.startsWith("operation:"),
  );
  const tasks = snapshot.tasks.tasks.filter(
    (task) =>
      task.agent?.observation === "unavailable" ||
      task.context?.phase === "outcome_unknown" ||
      task.context?.phase === "blocked" ||
      ["failed", "cancelled", "outcome_unknown"].includes(
        task.agent?.phase ?? task.lifecycle,
      ),
  );
  const refused = Object.values(snapshot.intents).filter(
    (intent) =>
      intent.state === "refused" &&
      !intent.cancelled &&
      !refusalAnswered(intent, snapshot.intents),
  );
  const recent = activityGroups(
    [...snapshot.activity]
      .filter((row) => activityCategory(row) === "requests")
      .sort((a, b) => b.at - a.at),
  ).slice(0, 3);
  const workspaceCount =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings.computer.workspaces.length
      : 0;
  const previousCheck = previousAppCheck(snapshot);
  const appChecking = connectorVerificationInFlight(snapshot, local);
  const restoring =
    snapshot.status === "starting" || snapshot.runtime === "starting";
  const connectionPending = snapshot.activity.some(
    (entry) =>
      entry.inFlight === true &&
      entry.outcome === "pending" &&
      [
        "connection.start",
        "connection.repair",
        "connector.repair",
        "connection.health",
      ].includes(entry.kind),
  );
  const progress =
    !snapshot.independentSession &&
    (restoring ||
      checking ||
      snapshot.connectionChecking === true ||
      connection.restoring ||
      appChecking ||
      (checklist.completed && connectionPending));
  const progressTitle = restoring
    ? "Starting Farol…"
    : connection.restoring
      ? "Connecting again…"
      : appChecking
        ? "Checking ChatGPT connection…"
        : connectionPending && !computer.localConnectionCurrent
          ? "Connecting to this Mac…"
          : "Checking connection…";
  const progressDetail = restoring
    ? "Loading your saved setup and connection."
    : connection.restoring
      ? "Farol is restoring your saved connection by itself. Your saved setup stays in place."
      : appChecking
        ? "Waiting for ChatGPT to confirm it can reach this Mac."
        : "Checking the local connection. Your saved setup stays in place.";
  async function checkNow() {
    const latest = facade.getSnapshot();
    if (
      checking ||
      !commandAllowed(
        latest,
        "connector.check-health",
        undefined,
        retainedSetupIntents(facade, latest),
      ) ||
      latest.update.phase === "applying"
    )
      return;
    setChecking(true);
    try {
      const result = await facade.configure(
        { kind: "connector.check-health" },
        "settings:connector.check-health:",
      );
      setCheckResult(
        result.state === "applied"
          ? `Connection check finished at ${new Date().toLocaleTimeString()}.`
          : result.state === "unknown"
            ? "The check has no confirmed result. Review Unresolved actions."
            : "The check could not finish. Review Setup.",
      );
    } finally {
      setChecking(false);
    }
  }
  const [connecting, setConnecting] = useState(false);
  // The one step where Farol will not connect by itself: a repair of what was
  // saved. A step that cannot be taken here opens the page that says why.
  async function connectNow() {
    const latest = facade.getSnapshot();
    const review = () =>
      facade.navigate({ area: "setup", setupStep: "connection" });
    if (
      !commandAllowed(
        latest,
        "connector.repair",
        undefined,
        retainedSetupIntents(facade, latest),
      ) ||
      latest.update.phase === "applying"
    )
      return review();
    setConnecting(true);
    try {
      const result = await facade.configure(
        { kind: "connector.repair" },
        "settings:connector.repair:",
      );
      if (result.state !== "applied") review();
    } finally {
      setConnecting(false);
    }
  }
  return (
    <div className="home-candidate" data-home-view="overview">
      <h1>Home</h1>
      {snapshot.independentSession ? (
        <section
          className="home-status-card home-health-warning"
          role="status"
          aria-label="New session with limited tools"
        >
          <div>
            <h2>New session · tools limited</h2>
            <p>
              Your setup and previous activity are saved. File changes and
              commands are paused until their current resources can be confirmed
              safe.
            </p>
          </div>
        </section>
      ) : null}
      {snapshot.configuration?.status === "error" ? (
        <section className="home-status-card home-health-warning" role="status">
          <div>
            <h2>Setup evidence is unavailable</h2>
            <p>
              Review Setup before making changes to your saved configuration.
            </p>
          </div>
          <button
            onClick={() =>
              facade.navigate({ area: "setup", setupStep: "connection" })
            }
          >
            Review setup
          </button>
        </section>
      ) : progress ? (
        <ConnectionProgress
          key={progressTitle}
          title={progressTitle}
          detail={progressDetail}
          appChecking={appChecking}
          checking={checking}
          waits={connection.restoring}
          facade={facade}
        />
      ) : checklist.completed &&
        !working &&
        !checking &&
        !snapshot.independentSession ? (
        <section
          className="home-status-card home-health-warning"
          aria-label={
            connection.notConnected
              ? "Not connected"
              : workspaceFocus
                ? "Workspace needs attention"
                : "Connection needs attention"
          }
          role="status"
        >
          <div>
            <h2>
              {connection.notConnected
                ? "Not connected"
                : connection.connected
                  ? "Connected · workspace needs attention"
                  : workspaceFocus
                    ? "Setup complete · workspace needs attention"
                    : "Setup complete · connection needs attention"}
            </h2>
            <p>
              {connection.notConnected ? (
                "Your setup is saved. Farol will not connect by itself now."
              ) : (
                <>
                  {connection.connected
                    ? "The tunnel is live. "
                    : "Your setup is saved. "}
                  {first?.description.replace("Completed during setup. ", "") ??
                    (connection.connected
                      ? "Review workspace access when you need folders or commands."
                      : "Checking the current connection.")}
                </>
              )}
            </p>
          </div>
          {connection.notConnected ? (
            <button
              className="primary"
              disabled={connecting}
              onClick={() => void connectNow()}
            >
              Connect
            </button>
          ) : (
            <button
              onClick={() =>
                facade.navigate({
                  area: "setup",
                  setupStep:
                    first?.step ??
                    (connection.connected
                      ? "attachment"
                      : workspaceFocus
                        ? "folders"
                        : "connection"),
                })
              }
            >
              {connection.connected
                ? first?.step === "attachment"
                  ? "Review workspaces"
                  : "Review setup"
                : workspaceFocus
                  ? "Review workspaces"
                  : "Review connection"}
            </button>
          )}
        </section>
      ) : !working &&
        !checking &&
        !(snapshot.independentSession && checklist.completed) ? (
        <section className="home-setup-card" aria-labelledby="home-setup-title">
          <h2 id="home-setup-title">Finish setup</h2>
          <p>Complete these four steps to connect ChatGPT to this Mac.</p>
          <ol className="home-setup-steps">
            {checklist.entries.map((entry, index) => (
              <li
                key={entry.step}
                data-state={
                  entry.state === "verified"
                    ? "done"
                    : entry === first
                      ? "current"
                      : "pending"
                }
                aria-current={entry === first ? "step" : undefined}
              >
                <span className="home-step-number" aria-hidden="true">
                  {entry.state === "verified" ? "✓" : index + 1}
                </span>
                <span>
                  {stepLabels[entry.step]}
                  <small>
                    {entry.state === "verified"
                      ? "Done"
                      : entry === first
                        ? entry.state === "pending"
                          ? "In progress"
                          : entry.state === "unknown"
                            ? "Result unconfirmed"
                            : "Next step"
                        : "Pending"}
                  </small>
                </span>
              </li>
            ))}
          </ol>
          <button
            className="primary"
            onClick={() =>
              facade.navigate({
                area: "setup",
                setupStep: first?.step ?? "attachment",
              })
            }
          >
            Continue setup
          </button>
        </section>
      ) : snapshot.independentSession ? null : (
        <>
          <section className="home-status-card" aria-label="Connection status">
            <span
              className="home-working-mark"
              data-attention={connection.attention || undefined}
              aria-hidden="true"
            >
              {checking
                ? "…"
                : connection.connected || connection.savedSetupReady
                  ? "✓"
                  : "!"}
            </span>
            <div>
              <h2>
                {checking
                  ? "Checking connection…"
                  : connection.transportNeedsAttention
                    ? "Connection needs attention"
                    : connection.connected
                      ? "Connected"
                      : connection.unconfirmedSavedSetup
                        ? "Connection not confirmed"
                        : connection.savedSetupReady
                          ? "Setup complete"
                          : "ChatGPT connection needs a check"}
              </h2>
              <p>
                {checking ? (
                  "Waiting for the current connection check."
                ) : connection.transportNeedsAttention ? (
                  snapshot.connectionStatus?.detail
                ) : (
                  <>
                    {connection.connected && computer.externalAccessVerified
                      ? "ChatGPT can reach this Mac"
                      : connection.connected && connection.savedSetupReady
                        ? "Your ChatGPT setup is saved"
                        : connection.connected
                          ? "The tunnel is live"
                          : connection.savedSetupReady
                            ? "Your ChatGPT setup is saved"
                            : "Connection available · Check the ChatGPT app connection"}{" "}
                    · {workspaceCount}{" "}
                    {workspaceCount === 1 ? "workspace" : "workspaces"}
                  </>
                )}
              </p>
              <details className="home-connection-details">
                <summary>Connection details</summary>
                <p>Local connection checked {checkedTime(snapshot)}.</p>
                {!(connection.connected && computer.externalAccessVerified) &&
                  previousCheck && (
                    <p>
                      {previousCheck.currentSettings
                        ? "Last ChatGPT verification"
                        : "Earlier ChatGPT verification (previous settings)"}
                      : {previousCheck.when}
                    </p>
                  )}
                {!connection.transportNeedsAttention &&
                  !connection.unconfirmedSavedSetup &&
                  (connection.connected || connection.savedSetupReady) && (
                    <button
                      disabled={
                        snapshot.update.phase === "applying" ||
                        !commandAllowed(
                          snapshot,
                          "connector.check-health",
                          undefined,
                          local,
                        )
                      }
                      onClick={() => void checkNow()}
                    >
                      Check local connection
                    </button>
                  )}
              </details>
            </div>
            {connection.transportNeedsAttention ? (
              <button
                onClick={() =>
                  facade.navigate({ area: "setup", setupStep: "connection" })
                }
              >
                Review connection
              </button>
            ) : connection.connected ||
              connection.savedSetupReady ||
              checking ? null : (
              <button
                onClick={() =>
                  facade.navigate({ area: "setup", setupStep: "attachment" })
                }
              >
                Review ChatGPT connection
              </button>
            )}
          </section>
          {(actionable.length > 0 ||
            tasks.length > 0 ||
            refused.length > 0) && (
            <section
              className="home-attention"
              aria-labelledby="home-attention-title"
            >
              <h2 id="home-attention-title">Needs attention</h2>
              {actionable.map((item) => (
                <button
                  className="home-row"
                  key={item.id}
                  onClick={() => facade.overlay("unresolved-actions")}
                >
                  <span className="home-row-label">
                    {item.label}
                    <small>
                      {item.state === "unknown"
                        ? "Its result is unconfirmed"
                        : "Waiting for its result"}
                    </small>
                  </span>
                  <span className="home-link">Review</span>
                </button>
              ))}
              {tasks.map((task) => (
                <button
                  className="home-row"
                  key={`${task.taskId}:${task.turnId}`}
                  onClick={() => {
                    const latest = facade.getSnapshot();
                    const match = latest.tasks.tasks.find(
                      (item) =>
                        item.taskId === task.taskId &&
                        item.turnId === task.turnId,
                    );
                    if (
                      latest.status === "current" &&
                      latest.runtime === "ready" &&
                      match &&
                      match.agent?.observation !== "unavailable"
                    )
                      facade.navigate({
                        area: "chatgpt",
                        taskId: match.taskId,
                      });
                    else facade.navigate({ area: "activity" });
                  }}
                >
                  <span className="home-row-label">
                    {task.label}
                    <small>{taskStatus(task)}</small>
                  </span>
                  <span className="home-link">Review</span>
                </button>
              ))}
              {refused.map((intent) => (
                <button
                  className="home-row"
                  key={intent.id}
                  onClick={() => facade.navigate({ area: "setup" })}
                >
                  <span className="home-row-label">
                    An action could not finish
                    <small>Review setup before trying again</small>
                  </span>
                  <span className="home-link">Review</span>
                </button>
              ))}
            </section>
          )}
        </>
      )}
      {(working || recent.length > 0) && (
        <section className="home-recent" aria-labelledby="home-recent-title">
          <div className="home-section-title">
            <h2 id="home-recent-title">Recent activity</h2>
            <button onClick={() => facade.navigate({ area: "activity" })}>
              Show all
            </button>
          </div>
          {recent.map((group) => {
            const event =
              group.find((item) => item.kind === "computer_shell_start") ??
              group[0]!;
            const result = activityGroupResult(group);
            return (
              <button
                className="home-row"
                key={event.id}
                onClick={() =>
                  facade.navigate({ area: "activity", activityId: event.id })
                }
              >
                <time>
                  {Number.isFinite(event.at) && Math.abs(event.at) <= 8.64e15
                    ? new Date(event.at).toLocaleTimeString(undefined, {
                        hour: "2-digit",
                        minute: "2-digit",
                      })
                    : "Time unavailable"}
                </time>
                <span className="home-row-label">{event.label}</span>
                <span className="home-event-state">
                  {group.length > 1 ||
                  event.kind === "computer.process.terminal" ||
                  event.code === "CHATGPT_SEND_REQUESTED"
                    ? result.text
                    : eventState(event.phase)}
                </span>
              </button>
            );
          })}
          {!recent.length && (
            <p className="description">
              Activity will appear here as you use Farol.
            </p>
          )}
        </section>
      )}
      {checkResult && (
        <p role="status" className="home-check-result">
          {checkResult}
        </p>
      )}
    </div>
  );
}
