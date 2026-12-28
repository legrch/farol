// The frame of the settings pages: which page stands, and what it says where the
// settings were never read.
import { engineDown } from "../../../../../src/pkg/ipc/runtime";
import { useActions } from "../../command/owner";
import type { PageProps, SettingsProps } from "../../command/actions";
import { AppearancePage } from "./appearance";
import { General, SupportGroup } from "./general";
import { Shortcuts } from "./shortcuts";

export function Settings({ snapshot, facade }: SettingsProps) {
  const configuration = snapshot.configuration;
  const {
    actions,
    settings: displayedSettings,
    saidText,
    composition,
  } = useActions(snapshot, facade);
  // An engine that is down says so itself; no page asks for a refresh then.
  const down = engineDown(snapshot.engine);
  if (!displayedSettings)
    return (
      <div className="settings-page">
        <h2>Settings</h2>
        {!down && (
          <>
            <p className="notice">
              Settings are unavailable. Refresh the current state before making
              changes.
            </p>
            <button className="subtle" onClick={() => void actions.refresh()}>
              Refresh status
            </button>
          </>
        )}
        <SupportGroup actions={actions} />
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
  };
  return (
    <div className="settings-page" {...composition}>
      {!down && configuration?.status !== "ready" ? (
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
    </div>
  );
}
