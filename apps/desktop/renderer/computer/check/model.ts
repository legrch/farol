// What the check's page derives from the snapshot, the settings and what this
// window has asked for, without drawing.
import { engineDown } from "../../../../../src/pkg/ipc/runtime";
import { connectorWorkspaceSelection } from "../../../../../src/pkg/product-settings/choice";
import {
  connectorAppTested,
  selectedConnectorApp,
} from "../../../../../src/pkg/product-settings/connector-app-selection";
import {
  SecureMcpAppSelectionSchema,
  SeparateAppVerificationScopeSchema,
  type ProductSettings,
} from "../../../../../src/pkg/product-settings/contract";
import { separateAppVerificationScopeCurrent } from "../../../../../src/pkg/product-settings/verification";
import { pendingStarts } from "../connection/cancel";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { signInStep } from "../../chat/session/step";
import { stepNames, type SetupCheckResult } from "../../checkpoint/model";
import { unknownOwner } from "../../checkpoint/unknown";
import { actionFeedback } from "../../command/words";
import { intention } from "../../command/intents";
import type { Actions } from "../../command/actions";
import { computerSetup } from "../connection/ready";
import { connectionStep } from "../connection/step";
import { foldersStep } from "../folder/step";
import type { Separate } from "./run";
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

/** Whether a fresh test can be prepared by connecting this Mac again. */
export function canPrepareTest(
  current: WindowSnapshot,
  local: readonly Intent[],
): boolean {
  if (current.configuration?.status !== "ready") return false;
  return (
    computerSetup(current).canReconnect &&
    !computerSetup(current).facts.outcomeUnknown &&
    current.configuration.settings.connectors.secureMcp.challenge === null &&
    !attachmentStep(current, false, local).allowed
  );
}

export type CheckPage = Readonly<{
  /** A test needs the engine; the app's own name and values stay in view. */
  down: boolean;
  app: Readonly<{
    heading: string;
    description: string;
    nameChanged: boolean;
    nameValid: boolean;
    offerSave: boolean;
  }>;
  /** What the automatic read of a saved confirmation is made for. */
  confirmation: Readonly<{
    waiting: boolean;
    observable: boolean;
    binding: string;
  }>;
  separate: Separate;
  button: Readonly<{
    disabled: boolean;
    describedBy: "setup-test-blocked" | "setup-test-earlier" | undefined;
    title: string | undefined;
    label: string;
  }>;
  heading: string;
  hint: string;
  gate: Readonly<{
    failures: readonly string[];
    state: string;
    awaiting: true | undefined;
    heading: string;
    sentence: string | null;
    /** What the notice offers to do about it, and how it says so. */
    action: Readonly<{
      does: NonNullable<SetupCheckResult["action"]>;
      label: string;
      disabled: boolean;
    }> | null;
  }>;
  earlier: Readonly<{
    step: "signin" | "folders" | "connection";
    name: string | undefined;
    sentence: string;
  }> | null;
  /** What stands under the notice: one of these. */
  below:
    | Readonly<{ kind: "passed"; heading: string; reached: string }>
    | Readonly<{ kind: "waiting" }>
    | Readonly<{ kind: "prepare"; disabled: boolean }>
    | Readonly<{ kind: "ready"; note: string | null }>;
  /** A refused or unconfirmed repair, which the step's check does not count. */
  repair: string | null;
  starting: boolean;
}>;

export function checkPage({
  snapshot,
  settings,
  local,
  appName,
  checking,
  refreshing,
  testing,
  result,
  separateAsked,
  allowed,
}: Readonly<{
  snapshot: WindowSnapshot;
  settings: ProductSettings;
  local: readonly Intent[];
  appName: string;
  /** A test of this page runs. */
  checking: boolean;
  /** A read of the saved confirmation runs. */
  refreshing: boolean;
  /** A Ping of this window runs. */
  testing: boolean;
  result: Intent | null | undefined;
  separateAsked(binding: string): boolean;
  allowed: Actions["allowed"];
}>): CheckPage {
  const connector = settings.connectors.secureMcp;
  const nameChanged =
    appName !== selectedAppName(snapshot.environment, connector);
  // A finished Setup is about the tunnel it used. A proof or an app choice of
  // another tunnel says nothing about this one.
  const replaced = [
    connector.attachment ?? connector.lastVerifiedAttachment,
    connector.chatgptApp,
  ].some((made) => made != null && made.tunnelId !== connector.tunnelId);
  const dismissed = settings.setup.journey.dismissed;
  const savedSetup = dismissed && !nameChanged && !replaced;
  const tested = connectorAppTested(connector);
  const nameValid = SecureMcpAppSelectionSchema.safeParse({
    name: appName,
    tunnelId: connector.tunnelId,
    connectorGeneration: connector.generation,
  }).success;
  const setup = computerSetup(snapshot);
  const failed =
    (result?.state === "refused" && !result.cancelled) ||
    result?.state === "unknown";
  const gate = attachmentStep(snapshot, nameChanged, local);
  const starting = pendingStarts(snapshot, local).length > 0;
  const unconfirmedTest =
    connector.appVerificationPending === true ||
    snapshot.intents["settings:connector.verify-app:"]?.state === "unknown";
  const waitingForConfirmation =
    !gate.waited &&
    !gate.allowed &&
    !checking &&
    (gate.state !== "pending" || refreshing) &&
    (gate.state === "unknown" || unconfirmedTest);
  const needsNewTest = !nameChanged && canPrepareTest(snapshot, local);
  const separateParsed = SeparateAppVerificationScopeSchema.safeParse({
    ownerAuthorized: true,
    appName,
    tunnelId: connector.tunnelId,
    connectorGeneration: connector.generation,
    computerGeneration: settings.computer.generation,
    runtimeGeneration: connector.runtime?.runtimeGeneration,
    buildId: snapshot.buildId,
    challengeSha256: connector.challenge?.challengeSha256,
    workspaceId: connectorWorkspaceSelection(settings),
  });
  const separateExpected =
    separateParsed.success &&
    !nameChanged &&
    setup.canVerifySeparateEmbeddedApp &&
    separateAppVerificationScopeCurrent(
      settings,
      separateParsed.data,
      snapshot.buildId ?? "",
    )
      ? separateParsed.data
      : null;
  // This only selects the command. Main owns the native confirmation for each
  // fresh attempt; IPC metadata is never treated as owner consent.
  const separateBinding = separateExpected
    ? JSON.stringify(separateExpected)
    : null;
  const separateAvailable =
    separateBinding !== null && !separateAsked(separateBinding);
  const testDisabled =
    dismissed && !nameChanged
      ? checking ||
        !nameValid ||
        (waitingForConfirmation && !separateAvailable) ||
        !allowed("connector.verify-app")
      : checking ||
        (waitingForConfirmation && !separateAvailable) ||
        needsNewTest ||
        !nameValid ||
        !(separateAvailable
          ? allowed("connector.verify-separate-app") &&
            setup.canVerifySeparateEmbeddedApp
          : allowed("connector.verify-app") && setup.canVerifyEmbeddedApp);
  // A refused or unconfirmed result is never covered by the saved one, and
  // neither is a wait for an earlier connection's client.
  const showSavedSetup =
    savedSetup &&
    !gate.waited &&
    !checking &&
    !testing &&
    !unconfirmedTest &&
    gate.state !== "refused" &&
    gate.state !== "unknown";
  const owner = unknownOwner(snapshot, local);
  // What keeps the test itself from running; workspace access does not.
  const blocker =
    owner ??
    (!setup.embeddedReady
      ? "signin"
      : !setup.localConnectionCurrent
        ? "connection"
        : null);
  // The step that keeps the test from running, or a new owner from finishing
  // after it passed. A finished setup is led only to a step that holds an
  // unconfirmed action. A test that has to be prepared says so itself.
  const earlierStep =
    (!dismissed || owner === "connection" || owner === "folders") &&
    // A window that is not current cannot tell which step is unfinished.
    snapshot.status === "current" &&
    snapshot.runtime === "ready" &&
    snapshot.update.phase !== "applying" &&
    !checking &&
    // An unconfirmed test is its own end; anything else unconfirmed belongs
    // to the step that holds it.
    !(waitingForConfirmation && unconfirmedTest) &&
    gate.state !== "pending"
      ? (gate.allowed
          ? (["signin", "folders", "connection"] as const)
          : testDisabled && !needsNewTest && blocker
            ? [blocker]
            : []
        ).find((step) => !earlierSteps[step](snapshot, false, local).allowed)
      : undefined;
  const earlierName = earlierStep && stepNames[earlierStep];
  const blocked = waitingForConfirmation && !showSavedSetup;
  return {
    down: engineDown(snapshot.engine),
    app: {
      heading: savedSetup ? "Your ChatGPT app" : "1. Add your app in ChatGPT",
      description: savedSetup
        ? tested
          ? "Your app was added and tested during setup."
          : "Your app was added during setup."
        : "Create a new app, or use the one already connected to this tunnel.",
      nameChanged,
      nameValid,
      // A prefilled name is not a saved choice.
      offerSave:
        nameChanged ||
        (selectedConnectorApp(connector) === null &&
          connector.tunnelId !== null),
    },
    confirmation: {
      waiting: waitingForConfirmation,
      observable: allowed("connector.check-attachment"),
      binding: `${snapshot.buildId}:${connector.runtime?.runtimeGeneration}:${connector.challenge?.challengeSha256}`,
    },
    separate: {
      expected: separateExpected,
      binding: separateBinding,
      available: separateAvailable,
    },
    button: {
      disabled: testDisabled,
      describedBy: blocked
        ? "setup-test-blocked"
        : earlierStep && testDisabled
          ? "setup-test-earlier"
          : undefined,
      title: blocked
        ? "The earlier test has no confirmed outcome yet."
        : undefined,
      label: checking || testing ? "Testing in ChatGPT…" : "Test in ChatGPT",
    },
    heading: savedSetup ? "Connection test" : "2. Check the connection",
    hint: gate.waited
      ? "A connection test can run once this Mac is connected again."
      : showSavedSetup && tested
        ? "A new connection test is optional. Current connection status is shown on Home."
        : waitingForConfirmation
          ? // Only a test that this button would send now is promised.
            separateAvailable && !testDisabled
            ? "Test in ChatGPT sends one new test message after confirmation. The earlier result stays in Activity and will not be repeated."
            : unconfirmedTest
              ? "An earlier test has no confirmed result. It will not be repeated. Refresh status to check its saved result."
              : "An earlier action has no confirmed result. Check its saved status before starting a test."
          : "Farol opens a separate chat, selects Instant and sends one test message to your app. The reply confirms that ChatGPT can reach this Mac — without reading file contents.",
    gate: {
      failures:
        !showSavedSetup && gate.state === "refused" && !waitingForConfirmation
          ? gate.failures
          : [],
      state: showSavedSetup ? (tested ? "success" : "missing") : gate.state,
      awaiting: blocked || undefined,
      heading: gate.waited
        ? "Previous connection"
        : showSavedSetup
          ? tested
            ? "App added and tested"
            : "App added"
          : gate.allowed
            ? "ChatGPT is connected"
            : waitingForConfirmation
              ? refreshing
                ? "Checking confirmation…"
                : "Waiting for confirmation"
              : gate.state === "pending"
                ? "Checking the connection…"
                : gate.state === "unknown"
                  ? "Waiting for ChatGPT confirmation"
                  : gate.state === "refused"
                    ? "The check stopped"
                    : "Ready when your app is added",
      sentence: gate.waited
        ? gate.waited
        : showSavedSetup
          ? tested
            ? "Setup is saved. View Home for the current connection status, or run a new test below when you need one."
            : "Choose Test in ChatGPT to confirm that ChatGPT reaches this Mac."
          : gate.state === "missing"
            ? earlierStep
              ? "The test has not run yet."
              : "Add the app above, then run the check once."
            : waitingForConfirmation
              ? unconfirmedTest
                ? "This Mac has not received confirmation. Check that the app in ChatGPT uses the tunnel ID shown above."
                : owner
                  ? gate.cause
                  : "An earlier action is not confirmed. Checking status will not repeat it or start a ChatGPT test."
              : gate.cause,
      action:
        gate.action && gate.state !== "missing" && !showSavedSetup
          ? {
              does: gate.action,
              label: waitingForConfirmation
                ? refreshing
                  ? "Refreshing…"
                  : "Refresh status"
                : gate.action.label,
              disabled: refreshing,
            }
          : null,
    },
    earlier: earlierStep
      ? {
          step: earlierStep,
          name: earlierName,
          sentence: gate.allowed
            ? `Finish ${earlierName} to start using Farol.`
            : dismissed
              ? `Open ${earlierName} first. The test cannot run until it is settled.`
              : `Finish ${earlierName} first. The test cannot run before it.`,
        }
      : null,
    below: gate.allowed
      ? {
          kind: "passed",
          heading: earlierStep ? "✓ The test passed" : "✓ Everything works",
          reached: setup.facts.hasFolder
            ? "access to the approved workspace"
            : "the workspace list",
        }
      : waitingForConfirmation
        ? { kind: "waiting" }
        : needsNewTest
          ? { kind: "prepare", disabled: checking || !nameValid }
          : {
              kind: "ready",
              note:
                !failed && !earlierStep && gate.state !== "unknown"
                  ? nameChanged
                    ? "Save the app name above before preparing a new test."
                    : savedSetup
                      ? "This test is optional. It does not change the connection status."
                      : setup.canVerifyEmbeddedApp
                        ? "Create the app above, then run the check once."
                        : "Finish sign-in, workspace and connection checks before testing in ChatGPT."
                  : null,
            },
    repair:
      failed && result?.id === intention("connector.repair")
        ? actionFeedback(result)
        : null,
    starting,
  };
}
