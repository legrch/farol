import type { Intent, WindowSnapshot } from "../../../src/ui/renderer/contract";
import { computerSetup } from "../../../src/ui/renderer/computer-setup";
import { connectorVerificationInFlight } from "../../../src/ui/renderer/setup-gate";
import { selectedConnectorApp } from "../../../src/pkg/product-settings/connector-app-selection";
import { dependencyFences } from "../../../src/ui/renderer/command-eligibility";
import { engineDown } from "../../../src/pkg/ipc/runtime";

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
  // A saved runtime that this core does not observe running is no connection:
  // Farol is giving it back, or it will not try by itself.
  const held =
    connector?.runtime?.state === "ready" ||
    connector?.runtime?.state === "unreachable";
  // While Go gives it back nothing may be saved: the start clears that first.
  const restoring =
    windowCurrent &&
    (snapshot.connectionRuntime === "resuming" ||
      (held && snapshot.connectionRuntime === "restoring"));
  const notConnected =
    windowCurrent &&
    held &&
    !restoring &&
    !snapshot.independentSession &&
    snapshot.connectionRuntime !== "running";
  const transportState = snapshot.connectionStatus?.state ?? null;
  // Failed transport stays attention even after the original expiry is gone.
  const transportNeedsAttention =
    !restoring &&
    !notConnected &&
    ["reconnecting", "unavailable", "action_required", "stopped"].includes(
      transportState ?? "",
    );
  // The green light is the live tunnel runtime. A missing or expired server
  // poll is not a user problem. Ping and the ChatGPT test must not be what
  // turns the light on, and sign-in or workspace checks must not turn it off.
  const tunnelLive =
    windowCurrent && computer.facts.runtimeCurrent && !transportNeedsAttention;
  const working =
    !tunnelLive &&
    !snapshot.independentSession &&
    snapshot.status !== "unavailable" &&
    snapshot.status !== "incompatible" &&
    !transportNeedsAttention &&
    (snapshot.connectionChecking === true ||
      snapshot.status === "starting" ||
      snapshot.runtime === "starting" ||
      verifying) &&
    !(verifying && computer.externalAccessVerified && !transportNeedsAttention);
  const checking = restoring || working;
  const setupFactsReady =
    computer.localConnectionCurrent &&
    !dependencyFences(snapshot, "computer", local).unknown &&
    setupRemembered;
  const savedSetupReady = tunnelLive && setupFactsReady;
  const connected = tunnelLive;
  const unconfirmedSavedSetup = false;
  // What stands before every other word about the connection.
  const unconnected = restoring
    ? "Connecting again…"
    : checking
      ? "Checking connection…"
      : notConnected
        ? "Not connected"
        : null;
  const label = unconnected
    ? unconnected
    : transportNeedsAttention
      ? "Connection needs attention"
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
  const text = unconnected
    ? unconnected
    : transportNeedsAttention
      ? "Connection needs attention"
      : connected
        ? "Connected"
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
    attention: !checking && !connected && !savedSetupReady,
    transportNeedsAttention,
    unconfirmedSavedSetup,
  };
}
