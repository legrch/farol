// What the page of the ChatGPT app derives from the snapshot, the settings and
// what this window has asked for, without drawing.
import { engineDown } from "../../../ipc/shell/runtime";
import {
  connectorConfirmed,
  selectedConnectorApp,
} from "../../../ipc/configuration/selected";
import {
  SecureMcpAppSelectionSchema,
  type ProductSettings,
} from "../../../ipc/configuration/contract";
import { pendingStarts } from "../connection/cancel";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { signInStep } from "../../chat/session/step";
import { stepNames, type SetupCheckResult } from "../../checkpoint/model";
import { unknownOwner } from "../../checkpoint/unknown";
import type { Actions } from "../../command/dispatch/actions";
import { computerSetup } from "../connection/ready";
import { connectionStep } from "../connection/step";
import { foldersStep } from "../folder/step";
import { attachmentStep } from "./step";

// The steps a test needs before it: the last step asks them.
const earlierSteps = {
  signin: signInStep,
  folders: foldersStep,
  connection: connectionStep,
};

/** The name shown for the app: the saved choice, else this environment's. */
export function selectedAppName(
  environment: WindowSnapshot["environment"],
  connector: ProductSettings["connectors"]["secureMcp"],
): string {
  const defaultName =
    environment === "dev"
      ? "Farol Dev"
      : environment === "owner-preview"
        ? "Farol Preview"
        : "Farol";
  return connector.chatgptApp?.name ?? defaultName;
}

export type CheckPage = Readonly<{
  /** A test needs the engine; the app's own name and values stay in view. */
  down: boolean;
  /** ChatGPT has called Farol over the tunnel and key of now. */
  confirmed: boolean;
  app: Readonly<{
    heading: string;
    description: string;
    nameValid: boolean;
    offerSave: boolean;
  }>;
  /** Whether the page holds its test back. */
  held: boolean;
  heading: string;
  hint: string;
  gate: Readonly<{
    failures: readonly string[];
    state: string;
    heading: string;
    sentence: string | null;
    action: SetupCheckResult["action"];
  }>;
  earlier: Readonly<{
    step: "signin" | "folders" | "connection";
    name: string;
    sentence: string;
  }> | null;
  passed: Readonly<{ heading: string }> | null;
  starting: boolean;
}>;

export function checkPage({
  snapshot,
  settings,
  local,
  appName,
  allowed,
}: Readonly<{
  snapshot: WindowSnapshot;
  settings: ProductSettings;
  local: readonly Intent[];
  appName: string;
  allowed: Actions["allowed"];
}>): CheckPage {
  const connector = settings.connectors.secureMcp;
  const nameChanged =
    appName !== selectedAppName(snapshot.environment, connector);
  // A finished Setup is about the tunnel it used. A confirmation or an app
  // choice of another tunnel says nothing about this one.
  const replaced = [connector.confirmed, connector.chatgptApp].some(
    (made) => made != null && made.tunnelId !== connector.tunnelId,
  );
  const dismissed = settings.setup.journey.dismissed;
  const savedSetup = dismissed && !nameChanged && !replaced;
  const confirmed = connectorConfirmed(settings);
  const nameValid = SecureMcpAppSelectionSchema.safeParse({
    name: appName,
    tunnelId: connector.tunnelId,
    connectorGeneration: connector.generation,
  }).success;
  const setup = computerSetup(snapshot);
  const gate = attachmentStep(snapshot, nameChanged, local);
  // What keeps the test from running. A finished, unchanged setup may test
  // whatever it holds but an unconfirmed action of another step.
  const owner = unknownOwner(snapshot, local);
  const blocker =
    owner ??
    (dismissed && !nameChanged
      ? null
      : !setup.embeddedReady
        ? "signin"
        : !setup.localConnectionCurrent
          ? "connection"
          : null);
  const held =
    !nameValid || blocker !== null || !allowed("connector.test-connection");
  // The step that keeps the test from running, or a new owner from finishing
  // after it passed. A finished setup is led only to a step that holds an
  // unconfirmed action.
  const earlierStep =
    (!dismissed || owner === "connection" || owner === "folders") &&
    // A window that is not current cannot tell which step is unfinished.
    snapshot.status === "current" &&
    snapshot.runtime === "ready" &&
    gate.state !== "pending"
      ? (gate.allowed
          ? (["signin", "folders", "connection"] as const)
          : blocker
            ? [blocker]
            : []
        ).find((step) => !earlierSteps[step](snapshot, false, local).allowed)
      : undefined;
  const showSavedSetup =
    savedSetup &&
    !gate.waited &&
    gate.state !== "refused" &&
    gate.state !== "unknown";
  return {
    down: engineDown(snapshot.engine),
    confirmed,
    app: {
      heading: savedSetup ? "Your ChatGPT app" : "1. Add your app in ChatGPT",
      description: savedSetup
        ? confirmed
          ? "Your app was added and tested during setup."
          : "Your app was added during setup."
        : "Create a new app, or use the one already connected to this tunnel.",
      nameValid,
      // A prefilled name is not a saved choice.
      offerSave:
        nameChanged ||
        (selectedConnectorApp(connector) === null &&
          connector.tunnelId !== null),
    },
    held,
    heading: savedSetup ? "Connection test" : "2. Check the connection",
    hint: gate.waited
      ? "A connection test can run once this Mac is connected again."
      : showSavedSetup && confirmed
        ? "A new connection test is optional. Current connection status is shown on Home."
        : "Send one test message. Farol marks the app as connected when ChatGPT answers through it.",
    gate: {
      failures:
        !showSavedSetup && gate.state === "refused" ? gate.failures : [],
      state: showSavedSetup ? (confirmed ? "success" : "missing") : gate.state,
      heading: gate.waited
        ? "Previous connection"
        : showSavedSetup
          ? confirmed
            ? "App added and tested"
            : "App added"
          : gate.allowed
            ? "ChatGPT is connected"
            : gate.state === "pending"
              ? "Checking the connection…"
              : gate.state === "unknown"
                ? "Check the last result"
                : gate.state === "refused"
                  ? "This step needs attention"
                  : "Ready when your app is added",
      sentence: gate.waited
        ? gate.waited
        : showSavedSetup
          ? confirmed
            ? "Setup is saved. View Home for the current connection status, or run a new test below when you need one."
            : "Choose Test in ChatGPT to confirm that ChatGPT reaches this Mac."
          : gate.state === "missing"
            ? earlierStep
              ? "The test has not run yet."
              : "Add the app above, then send the test."
            : gate.cause,
      action: gate.state !== "missing" && !showSavedSetup ? gate.action : null,
    },
    earlier: earlierStep
      ? {
          step: earlierStep,
          name: stepNames[earlierStep],
          sentence: gate.allowed
            ? `Finish ${stepNames[earlierStep]} to start using Farol.`
            : dismissed
              ? `Open ${stepNames[earlierStep]} first. The test cannot run until it is settled.`
              : `Finish ${stepNames[earlierStep]} first. The test cannot run before it.`,
        }
      : null,
    passed: gate.allowed
      ? { heading: earlierStep ? "✓ The test passed" : "✓ Everything works" }
      : null,
    starting: pendingStarts(snapshot, local).length > 0,
  };
}
