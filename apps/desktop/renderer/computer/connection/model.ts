// What the page "connect this Mac" decides without drawing, and how the window
// presents the connection.
import { engineDown } from "../../../ipc/shell/runtime";
import { selectedConnectorApp } from "../../../ipc/configuration/selected";
import {
  ConnectorTunnelIdSchema,
  type ProductSettings,
} from "../../../ipc/configuration/contract";
import { pendingStarts } from "./cancel";
import { anyStopUnconfirmed } from "../../command/feedback/stop";
import { dependencyFences } from "../../command/admission/fences";
import { recoverableKeyFence } from "./recovery";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import {
  connectionFacts,
  connectionState,
  connectionTone,
  connectionWords,
} from "../../../ipc/computer/tone";
import { computerSetup } from "./ready";
import { connectionStep } from "./step";
import { connectorVerificationInFlight } from "./verifying";

// The fence the key settles, retained by Go or only shown by the settings, read
// at the moment of sending. Go judges it.
export function recoveryClaim(snapshot: WindowSnapshot) {
  const recovery = recoverableKeyFence(snapshot);
  return recovery ? ({ recovery } as const) : {};
}

type Connector = ProductSettings["connectors"]["secureMcp"];

/** Whether something was typed here which is not saved. */
export function draftChanged(
  connector: Connector,
  tunnelId: string,
  keyTyped: boolean,
): boolean {
  return tunnelId !== (connector.tunnelId ?? "") || keyTyped;
}

/** Whether there is anything a Disconnect would end. */
export function stoppable(
  current: WindowSnapshot,
  local: readonly Intent[],
  resumes: boolean,
): boolean {
  return (
    anyStopUnconfirmed(current) ||
    resumes ||
    connectionPresentation(current, local).restoring ||
    pendingStarts(current, local).length > 0 ||
    (current.configuration?.status === "ready" &&
      current.configuration.settings.connectors.secureMcp.runtime !== null)
  );
}

type ConnectPage = Readonly<{
  connected: boolean;
  /** Whether what is typed, or saved, can be connected with. */
  valid: boolean;
  invalidField: "tunnel" | "key" | null;
  fieldError: string | null;
  keyPlaceholder: string;
  keyHint: string;
  /** What is said of a key change that did not finish. */
  recovery: string | null;
  connect: Readonly<{
    disabled: boolean;
    label: string;
    /** The id of what on the page holds Connect. */
    describedBy: string | undefined;
  }> | null;
  status: Readonly<{ live: boolean; text: string }> | null;
  disconnect: string | null;
  /** Why the window pauses this Mac, where that is what holds Connect. */
  pause: string | null;
  nextHint: boolean;
}>;

export function connectPage({
  snapshot,
  connector,
  local,
  tunnelId,
  keyTyped,
  keyValid,
  busy,
  result,
  resuming,
  allowed,
  pauseReason,
}: Readonly<{
  snapshot: WindowSnapshot;
  connector: Connector;
  local: readonly Intent[];
  tunnelId: string;
  /** Of the key the page is told only whether one is typed, and well formed. */
  keyTyped: boolean;
  keyValid: boolean;
  busy: boolean;
  result: Intent | null | undefined;
  /** Whether a folder change means to have the connection back. */
  resuming: boolean;
  /** Whether a key may be saved and connected now. */
  allowed: boolean;
  pauseReason: string | null;
}>): ConnectPage {
  const failed =
    (result?.state === "refused" && !result.cancelled) ||
    result?.state === "unknown";
  const changed = draftChanged(connector, tunnelId, keyTyped);
  const recovering = recoverableKeyFence(snapshot);
  const connected = connectionStep(snapshot, changed, local).allowed;
  const starting = pendingStarts(snapshot, local).length > 0;
  // A Stop nobody confirmed stays offered, whatever the saved runtime says.
  const stopUnconfirmed = anyStopUnconfirmed(snapshot);
  // The same live-tunnel light as the sidebar. A saved ready runtime stays
  // connected without a fresh server poll or a user Ping.
  const presentation = connectionPresentation(snapshot);
  const transportConnected = presentation.connected;
  // Farol is giving the saved connection back: nothing is asked of the owner.
  const restoring = presentation.restoring && !changed;
  const tunnelWritten = ConnectorTunnelIdSchema.safeParse(tunnelId).success;
  const valid = keyTyped
    ? tunnelWritten && keyValid
    : connector.credential === "stored" && tunnelId === connector.tunnelId;
  // A connect under way has cleared the key it was given; nothing is wrong.
  const invalidField =
    busy || valid || (tunnelId.length === 0 && !keyTyped)
      ? null
      : !tunnelWritten
        ? "tunnel"
        : "key";
  const fieldError =
    invalidField !== null
      ? invalidField === "tunnel"
        ? "Copy the complete tunnel ID from OpenAI Tunnels, without spaces."
        : !keyTyped
          ? "Paste the key shown when you created it in OpenAI."
          : "Paste the complete key without spaces or line breaks."
      : null;
  const helperMissing =
    (Boolean(result?.id.includes("discover-client")) ||
      result?.connectorSetup?.stoppedAt === "discovery") &&
    !connector.tunnelClient;
  const down = engineDown(snapshot.engine);
  // A key change under way raises the same fence: it is not left yet.
  const recoveryHint =
    !connected && !busy && !starting && recovering !== null && !down;
  const nextHint =
    !connected &&
    !failed &&
    !helperMissing &&
    !busy &&
    !recovering &&
    !down &&
    !restoring;
  // What holds Connect, said once: the first that applies, and only by an id
  // that is on the page. The gate's cause stands where nothing closer does.
  const pause = allowed ? null : pauseReason;
  const reason = busy
    ? undefined
    : fieldError
      ? "connection-field-error"
      : down
        ? "engine-notice"
        : recoveryHint && !keyTyped
          ? "connection-recovery"
          : !allowed
            ? pause
              ? "connection-blocked"
              : "setup-gate-cause"
            : valid
              ? undefined
              : nextHint
                ? "connection-next"
                : "setup-gate-cause";
  return {
    connected,
    valid,
    invalidField,
    fieldError,
    keyPlaceholder:
      connector.credential === "stored" ? "••••••••" : "Paste your key",
    keyHint:
      connector.credential === "stored"
        ? "Key saved on this Mac. Paste a new key only to replace it."
        : "Your key is saved privately on this Mac.",
    recovery:
      recoveryHint && recovering
        ? recovering.tunnelId === null
          ? "The last key change did not finish."
          : `The last key change for tunnel ${recovering.tunnelId} did not finish saving. Enter that key again to complete it, or connect with a new one.`
        : null,
    connect: connected
      ? null
      : {
          describedBy: reason,
          disabled:
            busy ||
            restoring ||
            !valid ||
            // The retry is the key's own: nothing else can complete it.
            (recovering !== null && !keyTyped) ||
            !allowed,
          label: busy
            ? "Connecting…"
            : restoring
              ? "Connecting again…"
              : changed && connector.runtime !== null
                ? "Save and connect"
                : "Connect",
        },
    status: connected
      ? {
          live: transportConnected,
          text: transportConnected ? "✓ Connected" : "Connection saved",
        }
      : null,
    disconnect:
      starting ||
      stopUnconfirmed ||
      resuming ||
      presentation.restoring ||
      (connector.runtime !== null && !presentation.notConnected)
        ? starting
          ? snapshot.configuration?.status === "ready" &&
            !snapshot.configuration.connectionOutcome &&
            ["health", "saved-health"].includes(
              snapshot.configuration.connectionStep ?? "",
            )
            ? "Disconnect"
            : "Cancel"
          : "Disconnect"
        : null,
    pause: reason === "connection-blocked" ? pause : null,
    nextHint,
  };
}

/** Presentation only. Current work and the last confirmed result stay distinct. */
export function connectionPresentation(
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
) {
  // Without the engine nothing is connected and nothing is being checked.
  if (engineDown(snapshot.engine))
    return {
      checking: false,
      connected: false,
      label: "Not connected",
      text: "Not connected",
      restoring: false,
      notConnected: false,
      savedSetupReady: false,
      attention: snapshot.engine === "stopped",
      transportNeedsAttention: false,
      unconfirmedSavedSetup: false,
    };
  const computer = computerSetup(snapshot);
  const settings =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings
      : null;
  const connector = settings?.connectors.secureMcp;
  const previous = connector?.lastVerifiedAttachment ?? connector?.attachment;
  // Remember onboarding across builds and runtime generations. This is only
  // presentation of the saved app choice, never current attachment authority.
  // Changing the app clears this history in the configuration owner.
  const setupRemembered = Boolean(
    settings?.setup.journey.dismissed &&
    connector &&
    previous &&
    previous.tunnelId === connector.tunnelId &&
    selectedConnectorApp(connector) !== null &&
    !settings.setup.connect.outcomeUnknown &&
    connector.appVerificationPending !== true,
  );
  const verifying = connectorVerificationInFlight(snapshot, local);
  const windowCurrent =
    snapshot.status === "current" && snapshot.runtime === "ready";
  const state = connectionState(
    connectionFacts({
      // What an out-of-date window holds of the runtime is not news.
      runtime:
        (windowCurrent ? snapshot.connectionRuntime : undefined) ?? "stopped",
      saved: windowCurrent ? connector?.runtime?.state : undefined,
      current: windowCurrent && computer.facts.runtimeCurrent,
      limited: snapshot.independentSession === true,
      // The app check of a verified app does not take its light away.
      checking:
        snapshot.status !== "unavailable" &&
        snapshot.status !== "incompatible" &&
        (snapshot.connectionChecking === true ||
          snapshot.status === "starting" ||
          snapshot.runtime === "starting" ||
          verifying) &&
        !(verifying && computer.externalAccessVerified),
      transport: snapshot.connectionStatus?.state ?? null,
    }),
  );
  // While Go gives it back nothing may be saved: the start clears that first.
  const restoring = state === "connecting-again";
  const notConnected = state === "not-connected";
  const transportNeedsAttention = state === "needs-attention";
  const checking = connectionTone(state) === "checking";
  // The green light is the live tunnel runtime. Ping and the ChatGPT test do
  // not turn it on, and sign-in or workspace checks do not turn it off.
  const connected = state === "connected";
  const setupFactsReady =
    computer.localConnectionCurrent &&
    !dependencyFences(snapshot, "computer", local).unknown &&
    setupRemembered;
  const savedSetupReady = connected && setupFactsReady;
  const unconfirmedSavedSetup = false;
  // What stands before every other word about the connection.
  const words =
    state === "connected" || state === "none" ? null : connectionWords[state];
  const label = words
    ? words
    : connected && computer.externalAccessVerified
      ? "Connected — ChatGPT can reach this Mac"
      : connected && setupRemembered
        ? "Connected — ChatGPT setup is saved"
        : connected
          ? "Connected — tunnel is live"
          : unconfirmedSavedSetup
            ? "Connection not confirmed — ChatGPT setup is saved"
            : computer.localConnectionCurrent
              ? "Connection available — ChatGPT connection needs a check"
              : "Not connected yet";
  const text = words
    ? words
    : connected
      ? connectionWords.connected
      : unconfirmedSavedSetup
        ? "Connection not confirmed"
        : computer.localConnectionCurrent
          ? "Connection available"
          : "Not connected yet";
  return {
    checking,
    connected,
    restoring,
    notConnected,
    label,
    text,
    savedSetupReady,
    attention: connectionTone(state) === "attention",
    transportNeedsAttention,
    unconfirmedSavedSetup,
  };
}
