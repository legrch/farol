import { useEffect, useMemo, useState } from "react";
import {
  commandAllowed,
  folderCheck,
  onlyFileMark,
  refusalAnswered,
} from "./command-eligibility";
import { computerSetup } from "../../../apps/desktop/renderer/computer/connection/ready";
import { connectorVerificationInFlight } from "../../../apps/desktop/renderer/computer/connection/verifying";
import { unknownOwner } from "../../../apps/desktop/renderer/checkpoint/unknown";
import { connectionPresentation } from "../../../apps/desktop/renderer/computer/connection/model";
import { setupChecklist } from "../../../apps/desktop/renderer/pages/setup/checklist";
import {
  busyPingRefusal,
  pingRefusalText,
} from "../../../apps/desktop/renderer/computer/check/words";
import { folderRefusal } from "../../../apps/desktop/renderer/computer/folder/refusals";
import {
  changeHeld,
  heldSaid,
  KEEP_SETTINGS,
} from "../../../apps/desktop/renderer/computer/settings/held";
import { everyStepRefusal } from "../../../apps/desktop/renderer/computer/settings/refusals";
import {
  setupProves,
  setupStepCheck,
} from "../../../apps/desktop/renderer/pages/setup/gate";
import { writtenRefusal } from "../../../apps/desktop/renderer/intents";
import { connectorRefusal } from "../remedy";
import { signedOutPage } from "./sign-in-presentation";
import { useSetupIntents, retainedSetupIntents } from "./settings";
import { unresolvedActions } from "../../../apps/desktop/renderer/actions";
import {
  activityCategory,
  activityGroups,
  activityGroupResult,
} from "../../../apps/desktop/renderer/computer/activity/model";
import { connectorWorkspaceSelection } from "../../pkg/product-settings/choice";
import { selectedConnectorApp } from "../../pkg/product-settings/connector-app-selection";
import type { RendererFacade, WindowSnapshot } from "./contract";
import { engineDown } from "../../pkg/ipc/runtime";

type Props = { snapshot: WindowSnapshot; facade: RendererFacade };

function ConnectionProgress({
  title,
  detail,
  slowDetail = "The current check is still in progress. Your setup remains saved.",
  appChecking,
  checking,
  waits,
  facade,
}: {
  title: string;
  detail: string;
  slowDetail?: string | undefined;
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
        <p>{slow ? slowDetail : detail}</p>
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
// What a refused row calls the action the owner asked for.
const actionNames: Readonly<Record<string, string>> = {
  "chatgpt.open-browser": "Opening ChatGPT",
  "chatgpt.open-sign-in": "Opening sign-in",
  "chatgpt.present-browser": "Opening ChatGPT",
  "chatgpt.verify": "Checking sign-in",
  "computer.add-workspace": "Adding a workspace",
  "computer.check-folder": "Checking a workspace",
  "computer.keep-settings": "Using the saved settings",
  "computer.remove-workspace": "Removing a workspace",
  "computer.rename": "Renaming a workspace",
  "computer.update-access": "Changing workspace access",
  "computer.update-commands": "Changing allowed commands",
  "computer.update-file-policy": "Changing file rules",
  "computer.update-git-history": "Changing Git history access",
  "computer.verify-workspace": "Checking a workspace",
  "connector.check-attachment": "Checking the ChatGPT app",
  "connector.check-health": "Checking the connection",
  "connector.discover-client": "Finding the connection helper",
  "connector.repair": "Repairing the connection",
  "connector.save-and-connect": "Saving and connecting",
  "connector.select-chatgpt-app": "Choosing the ChatGPT app",
  "connector.start": "Connecting",
  "connector.stop": "Disconnecting",
  "connector.verify-app": "Checking the ChatGPT app",
  "connector.verify-separate-app": "Checking the ChatGPT app",
  "support.export": "Exporting the support file",
};
const attachmentKinds = [
  "connector.verify-app",
  "connector.verify-separate-app",
  "connector.check-attachment",
  "connector.select-chatgpt-app",
];
// The Setup step that holds the control a refused action is made with.
function stepOf(kind: string) {
  if (attachmentKinds.includes(kind)) return "attachment";
  if (kind.startsWith("computer.")) return "folders";
  if (kind.startsWith("connector.")) return "connection";
  if (kind === "chatgpt.verify" || kind === "chatgpt.open-sign-in")
    return "signin";
  return undefined;
}
// What a finished setup still names when something needs its owner.
const problemNames = {
  signin: "sign-in",
  folders: "workspace",
  connection: "connection",
  attachment: "ChatGPT app",
  state: "connection",
};
const deepTestNames: Readonly<Record<string, string>> = {
  run: "The Full check",
  status: "Reading the Full check results",
  ack: "Confirming the Full check result",
};

/** A read-only landing page with explicit local diagnostics on demand. */
export function Home({ snapshot, facade }: Props) {
  const local = useSetupIntents(facade, snapshot);
  const checklist = setupChecklist(snapshot, false, local);
  const computer = computerSetup(snapshot);
  const connection = connectionPresentation(snapshot, local);
  // One unconfirmed action holds every step; only its own step can end it.
  const owner = unknownOwner(snapshot, local);
  const stepEntry = (step: string) =>
    checklist.entries.find((item) => item.step === step);
  const first =
    (!checklist.completed && owner ? stepEntry(owner) : undefined) ??
    checklist.entries.find(
      (item) =>
        item.liveState !== "verified" &&
        !(
          checklist.completed &&
          computer.localConnectionCurrent &&
          (item.step === "attachment" ||
            // The connection's own card says what the server answers it.
            (item.step === "connection" &&
              item.liveState === "needed" &&
              connection.transportNeedsAttention))
        ),
    );
  const working =
    !snapshot.independentSession &&
    snapshot.configuration?.status === "ready" &&
    snapshot.configuration.settings.setup.journey.dismissed &&
    (checklist.ready || (computer.localConnectionCurrent && !first));
  // A lost answer reads every step unconfirmed; only its owner is named.
  const named =
    first && (first.liveState !== "unknown" || first.step === owner)
      ? first.step
      : null;
  // The one thing a finished setup asks for first. A broken connection comes
  // before everything; a refused workspace check is a workspace problem even
  // while nothing is connected.
  const problem =
    !checklist.completed || working
      ? null
      : connection.notConnected || connection.transportNeedsAttention
        ? "connection"
        : owner === "folders" ||
            setupStepCheck(snapshot, "folders", false, local).state ===
              "refused"
          ? "folders"
          : snapshot.status !== "current" || snapshot.runtime !== "ready"
            ? "state"
            : !connection.connected &&
                (owner === "connection" ||
                  stepEntry("connection")?.liveState !== "verified")
              ? "connection"
              : owner === "signin"
                ? "signin"
                : named === "folders" || named === "attachment"
                  ? named
                  : connection.connected
                    ? null
                    : "connection";
  // The transport's own words, where the connection step still reads as done.
  const problemCause =
    problem === "state"
      ? "Farol's current state has not been read, so nothing here is confirmed."
      : problem === "connection" &&
          connection.transportNeedsAttention &&
          stepEntry("connection")?.liveState === "verified"
        ? snapshot.connectionStatus?.detail
        : problem
          ? stepEntry(problem)?.description.replace(
              "Completed during setup. ",
              "",
            )
          : undefined;
  // A page seen signed out. Setup stays finished; the owner is told, unless a
  // lost sign-in action is named first.
  const signedOut =
    checklist.completed && owner !== "signin" && signedOutPage(snapshot);
  const [checking, setChecking] = useState(false);
  const [checkResult, setCheckResult] = useState<string | null>(null);
  const unresolved = unresolvedActions(snapshot, local).filter(
    (action) => !action.inProgress,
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
  // A refusal stays only while it can still be true: no later attempt went
  // through, and no passing setup step proves what it was for. A busy Ping
  // sent nothing and ends by itself; the Ping button says it.
  const refused = Object.values(snapshot.intents).filter(
    (intent) =>
      intent.state === "refused" &&
      !intent.cancelled &&
      !refusalAnswered(intent, snapshot.intents) &&
      !(
        intent.id.startsWith("connection-test:run:") &&
        busyPingRefusal(intent.code)
      ) &&
      !setupProves(intent, snapshot, local),
  );
  // The log holds up to 20000 rows: gone through when it changes, and not
  // whenever something else in the window does.
  const recent = useMemo(
    () =>
      activityGroups(
        [...snapshot.activity]
          .filter((row) => activityCategory(row) === "requests")
          .sort((a, b) => b.at - a.at),
      ).slice(0, 3),
    [snapshot.activity],
  );
  const workspaceCount =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings.computer.workspaces.length
      : 0;
  const previousCheck = previousAppCheck(snapshot);
  const appChecking = connectorVerificationInFlight(snapshot, local);
  const restoring =
    snapshot.status === "starting" || snapshot.runtime === "starting";
  const updating = snapshot.update.phase === "applying";
  // Farol settles its own saved file mark; nothing is wrong while it looks.
  const checkingFolders =
    checklist.completed &&
    !connection.transportNeedsAttention &&
    !connection.notConnected &&
    onlyFileMark(snapshot, local) &&
    folderCheck(snapshot) === "checking";
  const connectionPending = useMemo(
    () =>
      snapshot.activity.some(
        (entry) =>
          entry.inFlight === true &&
          entry.outcome === "pending" &&
          [
            "connection.start",
            "connection.repair",
            "connector.repair",
            "connection.health",
          ].includes(entry.kind),
      ),
    [snapshot.activity],
  );
  const actionable = unresolved.filter(
    (action) =>
      !action.id.startsWith("operation:") &&
      // Farol is settling that one itself.
      !(checkingFolders && action.id === "setup:computer"),
  );
  // What the engine does or could do is not said while it is down: its own
  // line and message say that. What was last read of tasks stays.
  const down = engineDown(snapshot.engine);
  // What is under way and will end soon. A folder check, or Go giving the
  // connection back, can wait for as long as an Agent works, so neither takes
  // the other rows with it.
  const passing =
    updating ||
    restoring ||
    checking ||
    // A check brings no stopped connection back, so it does not stand over one.
    (!connection.notConnected &&
      (snapshot.connectionChecking === true || appChecking)) ||
    (checklist.completed && connectionPending);
  const progress =
    !down &&
    !snapshot.independentSession &&
    (passing || connection.restoring || checkingFolders);
  const [progressTitle, progressDetail] = updating
    ? ["Restarting to update…", "Your saved setup stays in place."]
    : restoring
      ? ["Starting Farol…", "Loading your saved setup and connection."]
      : connection.restoring
        ? [
            "Connecting again…",
            "Farol is restoring your saved connection by itself. Your saved setup stays in place.",
          ]
        : appChecking
          ? [
              "Checking ChatGPT connection…",
              "Waiting for ChatGPT to confirm it can reach this Mac.",
            ]
          : [
              connectionPending && !computer.localConnectionCurrent
                ? "Connecting to this Mac…"
                : checkingFolders &&
                    !checking &&
                    snapshot.connectionChecking !== true
                  ? "Checking workspaces…"
                  : "Checking connection…",
              checkingFolders
                ? "Farol is checking folder access. Your saved setup stays in place."
                : "Checking the local connection. Your saved setup stays in place.",
            ];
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
            : (everyStepRefusal(result) ??
              writtenRefusal(result) ??
              "The check could not finish. Review Setup."),
      );
    } finally {
      setChecking(false);
    }
  }
  const held = heldSaid(snapshot);
  const notSaved = changeHeld(snapshot);
  const [keepResult, setKeepResult] = useState("");
  async function keepSettings() {
    setKeepResult("");
    const result = await facade.configure(
      { kind: "computer.keep-settings" },
      "settings:computer.keep-settings:",
    );
    if (result.state === "applied") return;
    setKeepResult(
      result.state === "unknown"
        ? "Farol could not confirm that."
        : (everyStepRefusal(result) ??
            folderRefusal(result) ??
            "Farol did not take that. Open Setup and look at the folders."),
    );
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
      {held ? (
        <section
          className="home-status-card home-health-warning"
          role="status"
          aria-label="Access change not recorded"
        >
          <div>
            <h2>{notSaved ? "Check your last change" : "Restart Farol"}</h2>
            <p>{held}</p>
            {notSaved && keepResult ? <p>{keepResult}</p> : null}
          </div>
          {notSaved ? (
            <button
              disabled={
                !commandAllowed(
                  snapshot,
                  "computer.keep-settings",
                  undefined,
                  retainedSetupIntents(facade, snapshot),
                )
              }
              onClick={() => void keepSettings()}
            >
              {KEEP_SETTINGS}
            </button>
          ) : null}
        </section>
      ) : null}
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
      {!down && snapshot.configuration?.status === "error" ? (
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
          slowDetail={
            updating
              ? "The update is still being installed. Your setup remains saved."
              : undefined
          }
          appChecking={appChecking}
          checking={checking}
          waits={connection.restoring && !updating && !restoring}
          facade={facade}
        />
      ) : !down && problem && !checking && !snapshot.independentSession ? (
        <section
          className="home-status-card home-health-warning"
          aria-label={
            connection.notConnected
              ? "Not connected"
              : problem === "signin"
                ? "Sign-in needs attention"
                : problem === "folders"
                  ? "Workspace needs attention"
                  : problem === "attachment"
                    ? "ChatGPT app needs attention"
                    : "Connection needs attention"
          }
          role="status"
        >
          <div>
            <h2>
              {connection.notConnected
                ? "Not connected"
                : `${connection.connected ? "Connected" : "Setup complete"} · ${problemNames[problem]} needs attention`}
            </h2>
            <p>
              {connection.notConnected ? (
                "Your setup is saved. Farol will not connect by itself now."
              ) : (
                <>
                  {connection.connected
                    ? "The tunnel is live. "
                    : "Your setup is saved. "}
                  {problemCause}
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
              onClick={() => {
                if (problem === "state") void facade.refresh();
                else facade.navigate({ area: "setup", setupStep: problem });
              }}
            >
              {problem === "state"
                ? "Refresh state"
                : problem === "signin"
                  ? "Review sign-in"
                  : problem === "folders"
                    ? "Review workspaces"
                    : problem === "attachment"
                      ? "Review ChatGPT app"
                      : "Review connection"}
            </button>
          )}
        </section>
      ) : !down && !checklist.completed && !checking ? (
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
          {down ? null : (
            <section
              className="home-status-card"
              aria-label="Connection status"
            >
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
          )}
        </>
      )}
      {!(progress && passing) &&
        !snapshot.independentSession &&
        (checklist.completed || working || down) &&
        (signedOut ||
          actionable.length > 0 ||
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
                  {/* While the engine is down a row names no action. */}
                  {(!down && item.id.startsWith("settings:")
                    ? actionNames[item.id.split(":")[1]!]
                    : undefined) ?? item.label}
                  <small>
                    {item.state === "unknown"
                      ? "Its result is unconfirmed"
                      : "Waiting for its result"}
                  </small>
                </span>
                <span className="home-link">Review</span>
              </button>
            ))}
            {signedOut && (
              <button
                className="home-row"
                onClick={() =>
                  facade.navigate({ area: "setup", setupStep: "signin" })
                }
              >
                <span className="home-row-label">
                  ChatGPT is signed out
                  <small>Farol needs it for its tasks and checks.</small>
                </span>
                <span className="home-link">Sign in</span>
              </button>
            )}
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
            {refused.map((intent) => {
              const [group, kind = ""] = intent.id.split(":");
              const ping = group === "connection-test";
              const action =
                group === "deep-test" ? deepTestNames[kind] : actionNames[kind];
              const step = action ? stepOf(kind) : undefined;
              // The click goes where the row's words point.
              const inSetup =
                !ping &&
                (!action || /^(computer|connector|chatgpt)\./u.test(kind));
              const keySaved = intent.connectorSetup?.credentials === "saved";
              return (
                <button
                  className="home-row"
                  key={intent.id}
                  onClick={() =>
                    facade.navigate(
                      inSetup
                        ? {
                            area: "setup",
                            ...(step ? { setupStep: step } : {}),
                          }
                        : { area: "activity" },
                    )
                  }
                >
                  <span className="home-row-label">
                    {ping
                      ? "Ping did not go through"
                      : "An action could not finish"}
                    <small>
                      {ping
                        ? pingRefusalText(intent.code)
                        : (everyStepRefusal(intent) ??
                          (keySaved
                            ? "The key is saved, but Farol did not connect."
                            : null) ??
                          connectorRefusal(intent.code) ??
                          (action
                            ? `${action} did not go through.${intent.code === "CHATGPT_SIGN_IN_REQUIRED" ? " ChatGPT was signed out." : ""}`
                            : "Review setup before trying again"))}
                    </small>
                  </span>
                  <span className="home-link">Review</span>
                </button>
              );
            })}
          </section>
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
