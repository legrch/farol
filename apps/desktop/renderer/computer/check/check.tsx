// The page of the owner's ChatGPT app and its test.
import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import {
  retainedSetupIntents,
  useSettingsFeedback,
} from "../../command/feedback/feedback";
import type { PageProps } from "../../command/dispatch/actions";
import { AppSection } from "./app";
import { useAppName } from "./draft";
import {
  markSeparateTest,
  separateTestAsked,
  withdrawSeparateTest,
} from "./flow";
import { canPrepareTest, checkPage, selectedAppName } from "./model";
import { ConnectionTestButton, useConnectionTest } from "./probe";
import { useConfirmation, useRecheck } from "./recheck";
import { runTest } from "./run";
import { selectApp } from "./select";
import { VerifySection } from "./verify";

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
  const selectedName = selectedAppName(snapshot.environment, connector);
  const [appName, setAppName] = useAppName(selectedName);
  const nameChanged = appName !== selectedName;
  useEffect(() => {
    onSetupInputsChange?.(nameChanged);
  }, [nameChanged, onSetupInputsChange]);
  const busy = useRef(false);
  const [checking, setChecking] = useState(false);
  const connectionDetails = useRef<HTMLDListElement>(null);
  const confirmation = useConfirmation(actions, busy);
  const feedback = useSettingsFeedback(facade);
  const page = checkPage({
    snapshot,
    settings,
    local: retainedSetupIntents(facade, snapshot),
    appName,
    checking,
    refreshing: confirmation.refreshing,
    testing: freshTest.busy,
    result: feedback.pages["setup:attachment"]?.result,
    separateAsked: (binding) => separateTestAsked(facade, binding),
    allowed: (...args) => actions.allowed(...args),
  });
  useRecheck(
    facade,
    snapshot.destination,
    { ...page.confirmation, pending: connector.appVerificationPending },
    confirmation.check,
  );
  function reviewConnection() {
    connectionDetails.current?.scrollIntoView({ block: "center" });
    connectionDetails.current?.focus({ preventScroll: true });
  }
  const saveName = () =>
    selectApp(
      { busy, run: (...args) => actions.run(...args) },
      {
        appName,
        nameValid: page.app.nameValid,
        tunnelId: connector.tunnelId,
        connectorGeneration: connector.generation,
      },
    );
  const test = () =>
    runTest(
      {
        busy,
        snapshot: () => facade.getSnapshot(),
        run: (...args) => actions.run(...args),
        navigate: (destination) => facade.navigate(destination),
        checking: setChecking,
        asked: {
          mark: (binding) => markSeparateTest(facade, binding),
          withdraw: (binding) => withdrawSeparateTest(facade, binding),
        },
        changed: () => feedback.changed(),
      },
      {
        appName,
        nameValid: page.app.nameValid,
        nameChanged,
        dismissed: settings.setup.journey.dismissed,
        separate: page.separate,
      },
    );
  const testAction = (
    <button
      type="button"
      className="primary"
      disabled={page.button.disabled}
      aria-describedby={page.button.describedBy}
      title={page.button.title}
      onClick={() => void test()}
    >
      {page.button.label}
    </button>
  );
  const inFooter = setupStep === "attachment" && setupTestActionHost;
  return (
    <>
      {!page.down && setupStep === "attachment" && setupTestActionHost
        ? createPortal(testAction, setupTestActionHost)
        : null}
      <AppSection
        app={page.app}
        actions={actions}
        tunnelId={connector.tunnelId}
        appName={appName}
        checking={checking}
        details={connectionDetails}
        onName={setAppName}
        onSave={() => void saveName()}
      />
      {!page.down && (
        <VerifySection
          page={page}
          facade={facade}
          actions={actions}
          message={settings.setup.journey.dismissed ? freshTest.message : ""}
          told={confirmation.told}
          probe={
            settings.setup.journey.dismissed && !inFooter ? (
              <ConnectionTestButton
                facade={facade}
                disabled={nameChanged || !page.app.nameValid}
              />
            ) : null
          }
          action={setupStep !== "attachment" ? testAction : null}
          onRefresh={() => void confirmation.check()}
          onReview={reviewConnection}
          onPrepare={(current) =>
            canPrepareTest(current, retainedSetupIntents(facade, current))
          }
        />
      )}
    </>
  );
}
