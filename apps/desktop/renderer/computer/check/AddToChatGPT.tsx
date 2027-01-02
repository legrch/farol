// The page of the owner's ChatGPT app and its test.
import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { retainedSetupIntents } from "../../command/feedback/feedback";
import type { PageProps } from "../../command/dispatch/actions";
import { AppSection } from "./AppSection";
import { useAppName } from "./draft";
import { checkPage, selectedAppName } from "./model";
import { ConnectionTestButton } from "./ConnectionTestButton";
import { useConnectionTest } from "./tester";
import { TestSection } from "./TestSection";
import { keepChoice, selectApp } from "./select";

export function AddToChatGPT({
  settings,
  snapshot,
  facade,
  actions,
  onSetupInputsChange,
  setupStep,
  setupTestActionHost,
}: PageProps) {
  const test = useConnectionTest(facade);
  const connector = settings.connectors.secureMcp;
  const selectedName = selectedAppName(snapshot.environment, connector);
  const [appName, setAppName] = useAppName(selectedName);
  const nameChanged = appName !== selectedName;
  useEffect(() => {
    onSetupInputsChange?.(nameChanged);
  }, [nameChanged, onSetupInputsChange]);
  const busy = useRef(false);
  const [saving, setSaving] = useState(false);
  const page = checkPage({
    snapshot,
    settings,
    local: retainedSetupIntents(facade, snapshot),
    appName,
    allowed: (...args) => actions.allowed(...args),
  });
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
  const button = (
    <ConnectionTestButton
      facade={facade}
      primary
      quiet
      disabled={page.held || saving}
      describedBy={page.earlier ? "setup-test-earlier" : undefined}
      before={() =>
        keepChoice(
          {
            busy,
            saving: setSaving,
            snapshot: () => facade.getSnapshot(),
            run: (...args) => actions.run(...args),
          },
          { appName, nameValid: page.app.nameValid },
        )
      }
    />
  );
  const inFooter = setupStep === "attachment" && setupTestActionHost;
  return (
    <>
      {!page.down && inFooter
        ? createPortal(button, setupTestActionHost)
        : null}
      <AppSection
        app={page.app}
        actions={actions}
        tunnelId={connector.tunnelId}
        appName={appName}
        saving={saving}
        onName={setAppName}
        onSave={() => void saveName()}
      />
      {!page.down && (
        <TestSection
          page={page}
          facade={facade}
          actions={actions}
          message={
            test.state.phase === "done" && test.message && !page.confirmed
              ? "Sent. This step completes when ChatGPT calls Farol."
              : test.message
          }
          action={inFooter ? null : button}
        />
      )}
    </>
  );
}
