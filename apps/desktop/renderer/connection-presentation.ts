import type { Intent, WindowSnapshot } from "../../../src/ui/renderer/contract";
import { computerSetup } from "../../../src/ui/renderer/computer-setup";
import { connectorVerificationInFlight } from "../../../src/ui/renderer/setup-gate";
import { selectedConnectorApp } from "../../../src/pkg/product-settings/connector-app-selection";
import { dependencyFences } from "../../../src/ui/renderer/command-eligibility";
import { engineDown } from "../../../src/pkg/ipc/runtime";
import { connectionState, connectionTone, connectionWords } from "./tone";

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
  const state = connectionState({
    // What an out-of-date window holds of the runtime is not news.
    runtime:
      (windowCurrent ? snapshot.connectionRuntime : undefined) ?? "stopped",
    held:
      windowCurrent &&
      !snapshot.independentSession &&
      (connector?.runtime?.state === "ready" ||
        connector?.runtime?.state === "unreachable"),
    current: windowCurrent && computer.facts.runtimeCurrent,
    // The app check of a verified app does not take its light away.
    looking:
      !snapshot.independentSession &&
      snapshot.status !== "unavailable" &&
      snapshot.status !== "incompatible" &&
      (snapshot.connectionChecking === true ||
        snapshot.status === "starting" ||
        snapshot.runtime === "starting" ||
        verifying) &&
      !(verifying && computer.externalAccessVerified),
    transport: snapshot.connectionStatus?.state ?? null,
  });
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
