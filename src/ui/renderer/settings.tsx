import { UnresolvedActionsContent } from "../../../apps/desktop/renderer/unresolved";
import { useActions } from "../../../apps/desktop/renderer/command/owner";
import {
  retainedSetupIntents,
  useSetupIntents,
  useSettingsAttention,
} from "../../../apps/desktop/renderer/feedback";
export { retainedSetupIntents, useSetupIntents, useSettingsAttention };
import { engineDown } from "../../pkg/ipc/runtime";
import { General, SupportGroup } from "../../../apps/desktop/renderer/general";
import { AppearancePage } from "../../../apps/desktop/renderer/appearance";
import { Shortcuts } from "../../../apps/desktop/renderer/shortcuts";
import { Step } from "../../../apps/desktop/renderer/pages/setup/step";
import {
  type PageProps,
  type SettingsProps,
} from "../../../apps/desktop/renderer/page";
export type { SettingsProps };

export function Settings({
  snapshot,
  facade,
  setupStep,
  setupInputsChanged,
  onSetupInputsChange,
  setupTestActionHost,
  unresolvedSheet,
}: SettingsProps) {
  const configuration = snapshot.configuration;
  const {
    actions,
    settings: displayedSettings,
    said,
    saidText,
    composition,
  } = useActions(snapshot, facade, setupStep);
  if (unresolvedSheet)
    return (
      <UnresolvedActionsContent
        snapshot={snapshot}
        facade={facade}
        actions={actions}
      />
    );
  // An engine that is down says so itself; no page asks for a refresh then.
  const down = engineDown(snapshot.engine);
  if (!displayedSettings)
    return (
      <div className="settings-page">
        {!setupStep && <h2>Settings</h2>}
        {!down && (
          <>
            {/* In Setup this is why Continue is dimmed. */}
            <p
              className="notice"
              id={setupStep ? "setup-gate-cause" : undefined}
            >
              Settings are unavailable. Refresh the current state before making
              changes.
            </p>
            <button className="subtle" onClick={() => void actions.refresh()}>
              Refresh status
            </button>
          </>
        )}
        {!setupStep && <SupportGroup actions={actions} />}
        {saidText !== undefined && (
          <p className="description" role="status">
            {saidText}
          </p>
        )}
      </div>
    );
  const props: PageProps = {
    snapshot,
    facade,
    settings: displayedSettings,
    actions,
    setupStep,
    setupInputsChanged,
    onSetupInputsChange,
    setupTestActionHost,
  };
  return (
    <div className="settings-page" {...composition}>
      {!setupStep && !down && configuration?.status !== "ready" ? (
        <div className="notice" role="status">
          <p>Farol could not read the current settings.</p>
          <button
            type="button"
            className="text-button"
            onClick={() => void actions.refresh()}
          >
            Refresh status
          </button>
        </div>
      ) : null}
      {setupStep ? (
        <Step
          {...props}
          setupStep={setupStep}
          said={said}
          saidText={saidText}
        />
      ) : (
        <>
          {snapshot.destination.page === "appearance" ? (
            <AppearancePage {...props} />
          ) : snapshot.destination.page === "shortcuts" ? (
            <Shortcuts {...props} />
          ) : snapshot.destination.page === "general" ? (
            <General {...props} />
          ) : null}
          {saidText !== undefined && (
            <p className="description" role="status">
              {saidText}
            </p>
          )}
        </>
      )}
    </div>
  );
}
