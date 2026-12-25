import { createPortal } from "react-dom";
import {
  connectorAppTested,
  selectedConnectorApp,
} from "../../../src/pkg/product-settings/connector-app-selection";
import { engineDown } from "../../../src/pkg/ipc/runtime";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  SecureMcpAppSelectionSchema,
  SeparateAppVerificationScopeSchema,
  type ProductConfigurationCommand,
} from "../../../src/pkg/product-settings/contract";
import { connectorWorkspaceSelection } from "../../../src/pkg/product-settings/choice";
import { separateAppVerificationScopeCurrent } from "../../../src/pkg/product-settings/verification";
import { pendingStarts } from "../../../src/ui/renderer/cancel";
import { computerSetup } from "../../../src/ui/renderer/computer-setup";
import type {
  Destination,
  RendererFacade,
  WindowSnapshot,
} from "../../../src/ui/renderer/contract";
import { setupSections } from "../../../src/ui/renderer/setup-checklist";
import {
  setupStepCheck,
  unknownOwner,
} from "../../../src/ui/renderer/setup-gate";
import { ConnectionTestButton, useConnectionTest } from "./probe";
import {
  actionFeedback,
  intention,
  retainedSetupIntents,
  useSettingsFeedback,
} from "./intents";
import { Command, GateNotice, type PageProps } from "./page";
import { SetupWalkthrough } from "./walkthrough";

const requestedSeparateTests = new WeakMap<RendererFacade, Set<string>>();
const automaticAttachmentReads = new WeakMap<
  RendererFacade,
  { binding: string; destination: Destination }
>();

export function AddToChatGPT({
  settings,
  snapshot,
  facade,
  actions,
  onSetupInputsChange,
  setupStep,
  setupTestActionHost,
}: PageProps) {
  const freshTest = useConnectionTest(facade);
  const connector = settings.connectors.secureMcp;
  const defaultName =
    snapshot.environment === "dev"
      ? "Farol Dev"
      : snapshot.environment === "owner-preview"
        ? "Farol Preview"
        : "Farol";
  const selectedName = connector.chatgptApp?.name ?? defaultName;
  const [appName, setAppName] = useState(selectedName);
  const previousName = useRef(selectedName);
  useEffect(() => {
    if (appName === previousName.current) setAppName(selectedName);
    previousName.current = selectedName;
  }, [appName, selectedName]);
  const nameChanged = appName !== selectedName;
  // A finished Setup is about the tunnel it used. A proof or an app choice of
  // another tunnel says nothing about this one.
  const replaced = [
    connector.attachment ?? connector.lastVerifiedAttachment,
    connector.chatgptApp,
  ].some((made) => made != null && made.tunnelId !== connector.tunnelId);
  const savedSetup =
    settings.setup.journey.dismissed && !nameChanged && !replaced;
  const tested = connectorAppTested(connector);
  useEffect(() => {
    onSetupInputsChange?.(nameChanged);
  }, [nameChanged, onSetupInputsChange]);
  const nameValid = SecureMcpAppSelectionSchema.safeParse({
    name: appName,
    tunnelId: connector.tunnelId,
    connectorGeneration: connector.generation,
  }).success;
  const setup = computerSetup(snapshot);
  const busy = useRef(false);
  const [checking, setChecking] = useState(false);
  const connectionDetails = useRef<HTMLDListElement>(null);
  const readingConfirmation = useRef(false);
  const [refreshingConfirmation, setRefreshingConfirmation] = useState(false);
  const [confirmationRead, setConfirmationRead] = useState<string | null>(null);
  const feedback = useSettingsFeedback(facade);
  const result = feedback.pages["setup:attachment"]?.result;
  const failed =
    (result?.state === "refused" && !result.cancelled) ||
    result?.state === "unknown";
  const gate = setupStepCheck(
    snapshot,
    "attachment",
    nameChanged,
    retainedSetupIntents(facade, snapshot),
  );
  const starting =
    pendingStarts(snapshot, retainedSetupIntents(facade, snapshot)).length > 0;
  const unconfirmedTest =
    connector.appVerificationPending === true ||
    snapshot.intents["settings:connector.verify-app:"]?.state === "unknown";
  const waitingForConfirmation =
    !gate.waited &&
    !gate.allowed &&
    !checking &&
    (gate.state !== "pending" || refreshingConfirmation) &&
    (gate.state === "unknown" || unconfirmedTest);
  const checkConfirmation = useCallback(async () => {
    if (readingConfirmation.current || busy.current) return;
    readingConfirmation.current = true;
    setRefreshingConfirmation(true);
    setConfirmationRead(null);
    try {
      const observed = await actions.refresh();
      setConfirmationRead(
        observed?.state === "applied"
          ? "Status updated from this Dev’s saved confirmation."
          : observed?.code === "CONNECTOR_ATTACHMENT_NOT_FOUND"
            ? "No confirmation has reached this Dev. The earlier test remains unconfirmed."
            : observed?.state === "unknown"
              ? "The status read could not be confirmed. The saved attempt has been kept; it will not be repeated."
              : "Status refreshed. No new confirmation is available; no message was sent.",
      );
    } finally {
      readingConfirmation.current = false;
      setRefreshingConfirmation(false);
    }
  }, [actions]);
  const canObserveConfirmation = actions.allowed("connector.check-attachment");
  const observationBinding = `${snapshot.buildId}:${connector.runtime?.runtimeGeneration}:${connector.challenge?.challengeSha256}`;
  useEffect(() => {
    if (
      !waitingForConfirmation ||
      !connector.appVerificationPending ||
      !canObserveConfirmation ||
      (automaticAttachmentReads.get(facade)?.binding === observationBinding &&
        automaticAttachmentReads.get(facade)?.destination ===
          snapshot.destination)
    )
      return;
    automaticAttachmentReads.set(facade, {
      binding: observationBinding,
      destination: snapshot.destination,
    });
    void checkConfirmation();
  }, [
    waitingForConfirmation,
    connector.appVerificationPending,
    canObserveConfirmation,
    facade,
    observationBinding,
    snapshot.destination,
    checkConfirmation,
  ]);
  function reviewConnection() {
    connectionDetails.current?.scrollIntoView({ block: "center" });
    connectionDetails.current?.focus({ preventScroll: true });
  }
  const canPrepareTest = (current: WindowSnapshot) => {
    if (current.configuration?.status !== "ready") return false;
    return (
      computerSetup(current).canReconnect &&
      !computerSetup(current).facts.outcomeUnknown &&
      current.configuration.settings.connectors.secureMcp.challenge === null &&
      !setupStepCheck(
        current,
        "attachment",
        false,
        retainedSetupIntents(facade, current),
      ).allowed
    );
  };
  const needsNewTest = !nameChanged && canPrepareTest(snapshot);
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
    separateBinding !== null &&
    !requestedSeparateTests.get(facade)?.has(separateBinding);

  async function saveName() {
    if (!nameValid || busy.current || !connector.tunnelId) return;
    await actions.run({
      kind: "connector.select-chatgpt-app",
      name: appName,
      tunnelId: connector.tunnelId,
      connectorGeneration: connector.generation,
    });
  }
  async function test() {
    const dismissedSetup = settings.setup.journey.dismissed && !nameChanged;
    if (
      busy.current ||
      !nameValid ||
      (!dismissedSetup &&
        !(
          computerSetup(facade.getSnapshot()).canVerifyEmbeddedApp ||
          (separateAvailable &&
            separateExpected &&
            computerSetup(facade.getSnapshot()).canVerifySeparateEmbeddedApp)
        ))
    )
      return;
    busy.current = true;
    if (separateAvailable && separateBinding) {
      const requested = requestedSeparateTests.get(facade) ?? new Set<string>();
      requested.add(separateBinding);
      requestedSeparateTests.set(facade, requested);
      feedback.changed();
    }
    setChecking(true);
    try {
      const current = facade.getSnapshot();
      if (current.configuration?.status !== "ready") return;
      const saved = current.configuration.settings.connectors.secureMcp;
      if (!saved.tunnelId) return;
      if (
        saved.chatgptApp?.name !== appName ||
        saved.chatgptApp.tunnelId !== saved.tunnelId ||
        saved.chatgptApp.connectorGeneration !== saved.generation
      ) {
        if (
          (
            await actions.run({
              kind: "connector.select-chatgpt-app",
              name: appName,
              tunnelId: saved.tunnelId,
              connectorGeneration: saved.generation,
            })
          )?.state !== "applied"
        )
          return;
      }
      const latest = facade.getSnapshot();
      if (
        latest.destination !== current.destination ||
        latest.buildId !== current.buildId ||
        latest.configuration?.status !== "ready" ||
        latest.configuration.settings.connectors.secureMcp.generation !==
          saved.generation ||
        latest.configuration.settings.connectors.secureMcp.tunnelId !==
          saved.tunnelId
      )
        return;
      const command: ProductConfigurationCommand =
        separateAvailable && separateExpected
          ? {
              kind: "connector.verify-separate-app",
              expected: separateExpected,
            }
          : { kind: "connector.verify-app" };
      const pending = actions.run(command, (current) =>
        command.kind === "connector.verify-separate-app"
          ? current.configuration?.status === "ready" &&
            computerSetup(current).canVerifySeparateEmbeddedApp &&
            separateAppVerificationScopeCurrent(
              current.configuration.settings,
              command.expected,
              current.buildId ?? "",
            )
          : settings.setup.journey.dismissed ||
            computerSetup(current).canVerifyEmbeddedApp,
      );
      // Stamp the return before the host navigation microtask. The person
      // lands on ChatGPT and can come back to this step.
      if (
        facade.getSnapshot().intents[intention(command.kind)]?.state ===
        "pending"
      )
        facade.navigate({
          area: "chatgpt",
          taskId: "",
          connectionCheckReturn: true,
        });
      // A cancelled confirmation sent nothing, so the test may be asked again.
      if ((await pending)?.cancelled && separateBinding) {
        requestedSeparateTests.get(facade)?.delete(separateBinding);
        // The page that asked may be gone: the pages hear of it here.
        feedback.changed();
      }
    } finally {
      busy.current = false;
      setChecking(false);
    }
  }
  const testDisabled =
    settings.setup.journey.dismissed && !nameChanged
      ? checking ||
        !nameValid ||
        (waitingForConfirmation && !separateAvailable) ||
        !actions.allowed("connector.verify-app")
      : checking ||
        (waitingForConfirmation && !separateAvailable) ||
        needsNewTest ||
        !nameValid ||
        !(separateAvailable
          ? actions.allowed("connector.verify-separate-app") &&
            setup.canVerifySeparateEmbeddedApp
          : actions.allowed("connector.verify-app") &&
            setup.canVerifyEmbeddedApp);
  // A refused or unconfirmed result is never covered by the saved one, and
  // neither is a wait for an earlier connection's client.
  const showSavedSetup =
    savedSetup &&
    !gate.waited &&
    !checking &&
    !freshTest.busy &&
    !unconfirmedTest &&
    gate.state !== "refused" &&
    gate.state !== "unknown";
  const owner = unknownOwner(snapshot, retainedSetupIntents(facade, snapshot));
  // What keeps the test itself from running; workspace access does not.
  const blocker =
    owner ??
    (!setup.embeddedReady
      ? "signin"
      : !setup.localConnectionCurrent
        ? "connection"
        : null);
  const dismissed = settings.setup.journey.dismissed;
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
        ).find(
          (step) =>
            !setupStepCheck(
              snapshot,
              step,
              false,
              retainedSetupIntents(facade, snapshot),
            ).allowed,
        )
      : undefined;
  const earlierName = setupSections.find(([step]) => step === earlierStep)?.[1];
  const testAction = (
    <button
      type="button"
      className="primary"
      disabled={testDisabled}
      aria-describedby={
        waitingForConfirmation && !showSavedSetup
          ? "setup-test-blocked"
          : earlierStep && testDisabled
            ? "setup-test-earlier"
            : undefined
      }
      title={
        waitingForConfirmation && !showSavedSetup
          ? "The earlier test has no confirmed outcome yet."
          : undefined
      }
      onClick={() => void test()}
    >
      {checking || freshTest.busy ? "Testing in ChatGPT…" : "Test in ChatGPT"}
    </button>
  );
  // A test needs the engine; the app's own name and values stay in view.
  const down = engineDown(snapshot.engine);
  return (
    <>
      {!down && setupStep === "attachment" && setupTestActionHost
        ? createPortal(testAction, setupTestActionHost)
        : null}
      <section aria-label="Create the ChatGPT app">
        <h3>
          {savedSetup ? "Your ChatGPT app" : "1. Add your app in ChatGPT"}
        </h3>

        <p className="description">
          {savedSetup
            ? tested
              ? "Your app was added and tested during setup."
              : "Your app was added during setup."
            : "Create a new app, or use the one already connected to this tunnel."}
        </p>
        <SetupWalkthrough
          kind="chatgpt"
          openLink={
            <Command
              className="text-button"
              actions={actions}
              command={{ kind: "onboarding.open-help", destination: "chatgpt" }}
            >
              Open ChatGPT Apps
            </Command>
          }
        />
        <p className="description setup-connection-hint">
          Use this Mac’s tunnel ID in ChatGPT. A matching app name does not
          guarantee that the app connects to this Mac.
        </p>
        <dl
          className="setup-app-values"
          ref={connectionDetails}
          tabIndex={-1}
          aria-label="Connection details for this Mac"
        >
          <div>
            <dt>Name</dt>
            <dd>
              <input
                className="field"
                aria-label="ChatGPT app name"
                aria-invalid={!nameValid || undefined}
                aria-describedby={
                  nameValid
                    ? "chatgpt-app-name-hint"
                    : "chatgpt-app-name-hint chatgpt-app-name-error"
                }
                value={appName}
                maxLength={64}
                disabled={
                  checking || !actions.allowed("connector.select-chatgpt-app")
                }
                onChange={(event) => setAppName(event.currentTarget.value)}
              />
              <p className="description" id="chatgpt-app-name-hint">
                Use the exact name shown in ChatGPT. For a separate test app,
                use Farol Dev.
              </p>
              {/* A prefilled name is not a saved choice. */}
              {(nameChanged ||
                (selectedConnectorApp(connector) === null &&
                  connector.tunnelId !== null)) && (
                <button
                  type="button"
                  className="subtle"
                  disabled={
                    !nameValid ||
                    !actions.allowed("connector.select-chatgpt-app")
                  }
                  onClick={() => void saveName()}
                >
                  Save app name
                </button>
              )}
              {!nameValid && (
                <p
                  className="description"
                  id="chatgpt-app-name-error"
                  role="status"
                >
                  Enter 1–64 letters, numbers, spaces, periods, underscores or
                  hyphens. Start with a letter or number.
                </p>
              )}
            </dd>
          </div>
          <div>
            <dt>Connection</dt>
            <dd>Tunnel · {connector.tunnelId ?? "Connect this Mac first"}</dd>
          </div>
          <div>
            <dt>App authentication</dt>
            <dd>
              No additional sign-in
              <p className="description">
                Choose None in the app’s authentication settings. Your ChatGPT
                account stays signed in separately.
              </p>
            </dd>
          </div>
        </dl>
      </section>
      {!down && (
        <section className="setup-test" aria-label="Test in ChatGPT">
          <h3>{savedSetup ? "Connection test" : "2. Check the connection"}</h3>
          {settings.setup.journey.dismissed && freshTest.message && (
            <p role="status">{freshTest.message}</p>
          )}
          <p className="description" id="setup-test-blocked">
            {gate.waited
              ? "A connection test can run once this Mac is connected again."
              : showSavedSetup && tested
                ? "A new connection test is optional. Current connection status is shown on Home."
                : waitingForConfirmation
                  ? separateAvailable
                    ? "Test in ChatGPT sends one new test message after confirmation. The earlier result stays in Activity and will not be repeated."
                    : unconfirmedTest
                      ? "An earlier test has no confirmed result. It will not be repeated. Refresh status to check its saved result."
                      : "An earlier action has no confirmed result. Check its saved status before starting a test."
                  : "Farol opens a separate chat, selects Instant and sends one test message to your app. The reply confirms that ChatGPT can reach this Mac — without reading file contents."}
          </p>
          <GateNotice
            facade={facade}
            failures={
              !showSavedSetup &&
              gate.state === "refused" &&
              !waitingForConfirmation
                ? gate.failures
                : []
            }
            className="setup-result setup-gate-status"
            state={
              showSavedSetup ? (tested ? "success" : "missing") : gate.state
            }
            awaiting={(!showSavedSetup && waitingForConfirmation) || undefined}
          >
            <strong>
              {gate.waited
                ? "Previous connection"
                : showSavedSetup
                  ? tested
                    ? "App added and tested"
                    : "App added"
                  : gate.allowed
                    ? "ChatGPT is connected"
                    : waitingForConfirmation
                      ? refreshingConfirmation
                        ? "Checking confirmation…"
                        : "Waiting for confirmation"
                      : gate.state === "pending"
                        ? "Checking the connection…"
                        : gate.state === "unknown"
                          ? "Waiting for ChatGPT confirmation"
                          : gate.state === "refused"
                            ? "The check stopped"
                            : "Ready when your app is added"}
            </strong>
            <p>
              {gate.waited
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
                      : gate.cause}
            </p>
            {gate.action && gate.state !== "missing" && !showSavedSetup && (
              <button
                type="button"
                className="text-button"
                disabled={refreshingConfirmation}
                onClick={() => {
                  if (waitingForConfirmation) void checkConfirmation();
                  else if (gate.action?.kind === "refresh")
                    void actions.refresh();
                  else if (gate.action?.kind === "keep")
                    void actions.run({ kind: "computer.keep-settings" });
                  else if (gate.action?.kind === "chatgpt")
                    facade.navigate({
                      area: "chatgpt",
                      taskId: "",
                      connectionCheckReturn: true,
                    });
                  else
                    void actions.run({
                      kind: "onboarding.open-help",
                      destination: gate.action?.destination ?? "setup-guide",
                    });
                }}
              >
                {waitingForConfirmation
                  ? refreshingConfirmation
                    ? "Refreshing…"
                    : "Refresh status"
                  : gate.action.label}
              </button>
            )}
            {confirmationRead && (
              <p className="setup-confirmation-read" role="status">
                {confirmationRead}
              </p>
            )}
          </GateNotice>
          {settings.setup.journey.dismissed &&
          !(setupStep === "attachment" && setupTestActionHost) ? (
            <ConnectionTestButton
              facade={facade}
              disabled={nameChanged || !nameValid}
            />
          ) : null}
          {earlierStep && (
            <>
              <p className="description" id="setup-test-earlier">
                {gate.allowed
                  ? `Finish ${earlierName} to start using Farol.`
                  : dismissed
                    ? `Open ${earlierName} first. The test cannot run until it is settled.`
                    : `Finish ${earlierName} first. The test cannot run before it.`}
              </p>
              <button
                type="button"
                className="text-button"
                onClick={() =>
                  facade.navigate({ area: "setup", setupStep: earlierStep })
                }
              >
                Open {earlierName}
              </button>
            </>
          )}
          {gate.allowed ? (
            <div className="setup-success" role="status">
              <strong>
                {earlierStep ? "✓ The test passed" : "✓ Everything works"}
              </strong>
              <p>
                ChatGPT used Farol, reached this Mac and verified{" "}
                {setup.facts.hasFolder
                  ? "access to the approved workspace"
                  : "the workspace list"}
                . No file contents were read.
              </p>
            </div>
          ) : waitingForConfirmation ? (
            <>
              <button
                type="button"
                className="text-button setup-review-connection"
                onClick={reviewConnection}
              >
                Show connection details
              </button>
              <p className="description">
                Farol checks the saved confirmation automatically when you
                return here. Refresh status checks again without sending a
                message. The earlier test stays in Unresolved actions.
              </p>
            </>
          ) : needsNewTest ? (
            <>
              <p className="description">
                Prepare a fresh test for this app by refreshing this Mac’s
                connection. Your saved key and workspace settings stay in place.
              </p>
              <Command
                className="primary"
                actions={actions}
                command={{ kind: "connector.repair" }}
                disabled={checking || !nameValid}
                admit={canPrepareTest}
              >
                Prepare new test
              </Command>
            </>
          ) : (
            <>
              {!failed && !earlierStep && gate.state !== "unknown" && (
                <p className="description">
                  {nameChanged
                    ? "Save the app name above before preparing a new test."
                    : savedSetup
                      ? "This test is optional. It does not change the connection status."
                      : setup.canVerifyEmbeddedApp
                        ? "Create the app above, then run the check once."
                        : "Finish sign-in, workspace and connection checks before testing in ChatGPT."}
                </p>
              )}
              {setupStep !== "attachment" ? testAction : null}
            </>
          )}
          {/* The step's check does not count a refused repair. */}
          {failed && result?.id === intention("connector.repair") && (
            <p className="description" role="alert">
              {actionFeedback(result)}
            </p>
          )}
          {starting && (
            <Command actions={actions} command={{ kind: "connector.stop" }}>
              Cancel
            </Command>
          )}
        </section>
      )}
    </>
  );
}
