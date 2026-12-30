// When the setup step "connect this Mac" is done, and what is said of it.
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { connectorRefusal, connectionRefusal } from "./refusals";
import { savedSettings, type StepCheck } from "../../checkpoint/model";
import { readStep } from "../../checkpoint/read";
import { connectionRefused } from "../../checkpoint/completion";
import { tellStep } from "../../checkpoint/tell";

/** The actions whose goal the passing step proves. */
export const provenByConnection = [
  "connector.discover-client",
  "connector.start",
  "connector.repair",
  "connector.check-health",
] as const;

// The last key entered, where it was refused: the fence it left standing asks
// for a key again and would otherwise never say so.
function refusedKey(intents: readonly Intent[], snapshot: WindowSnapshot) {
  const order = (intent: Intent) => snapshot.setupCheckOrder?.[intent.id] ?? 0;
  const last = intents
    .filter(({ id }) => id.startsWith("settings:connector.save-and-connect:"))
    .reduce<Intent | undefined>(
      (latest, intent) =>
        latest && order(latest) > order(intent) ? latest : intent,
      undefined,
    );
  if (last?.state !== "refused" || last.cancelled) return null;
  const step = last.connectorSetup?.stoppedAt;
  return !step || step === "credentials" || step === "credential-admission"
    ? last
    : null;
}
function keyRefusal(last: Intent | null) {
  if (!last) return "";
  return last.code === "CONNECTOR_CREDENTIAL_STORE_FAILED"
    ? `${connectorRefusal(last.code)} `
    : last.code === "CONNECTOR_ALREADY_RUNNING" &&
        last.connectorSetup?.credentials === "refused"
      ? "An earlier connection is still running on this Mac. Wait for it to close, or restart your Mac. "
      : "Farol did not take the last key. ";
}
// Go gave up starting the lost connection again: Connect is the way on.
const KEEPS_STOPPING =
  "The connection keeps stopping. Farol tried three times in ten minutes; choose Connect to try again.";

export const connectionStep: StepCheck = (
  snapshot,
  inputsChanged = false,
  local = [],
) => {
  const connector = savedSettings(snapshot)?.connectors.secureMcp;
  const seen = readStep(snapshot, inputsChanged, local, {
    step: "connection",
    commands: [
      "connector.discover-client",
      "connector.save-and-connect",
      "connector.start",
      "connector.stop",
      "connector.repair",
      "connector.check-health",
    ],
    confirming: ["connector.check-health"],
    confirms: (intent) =>
      ["health", "saved-health", "complete", "saved-complete"].includes(
        intent.connectorSetup?.stoppedAt ?? "",
      ),
    fence: "computer",
    live: true,
    checked: connector?.runtime != null,
    // The saved runtime says only that the helper got ready here; what the server
    // answers it since is in the observed transport.
    turnedAway: connectionRefused(snapshot),
  });
  const { refusal, turnedAway } = seen;
  const helperMissing =
    (refusal?.id.startsWith("settings:connector.discover-client:") ||
      refusal?.connectorSetup?.stoppedAt === "discovery") &&
    !connector?.tunnelClient;
  const keyRefused = refusedKey(seen.intents, snapshot);
  return tellStep(seen, {
    label: "Connection",
    success: "This Mac is connected. Continue to add your app in ChatGPT.",
    stale:
      "The connection details changed or need checking again. Connect using the current details.",
    unfinished:
      snapshot.configuration?.status === "ready" &&
      snapshot.configuration.keepsStopping
        ? KEEPS_STOPPING
        : null,
    refused: turnedAway
      ? "OpenAI refuses this connection. Check that the tunnel still exists and that this key may use it."
      : connectionRefusal(refusal),
    unnamed: helperMissing
      ? "Farol could not verify its bundled connection helper. Reinstall Farol from a trusted release."
      : null,
    failed:
      "Connection could not be checked. Review this step before continuing.",
    leads: turnedAway
      ? { kind: "guide", label: "Open OpenAI Tunnels", destination: "tunnels" }
      : null,
    guide: helperMissing ? "Read the installation guide" : null,
    disconnect: "Choose Disconnect to end it, then connect again.",
    keyAgain: `${keyRefusal(keyRefused)}Enter the key again to connect this Mac.`,
    keyRefused,
  });
};
