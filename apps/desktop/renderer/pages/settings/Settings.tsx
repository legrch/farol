// The frame of the settings pages: which page stands, and what it says where the
// settings were never read.
import { engineDown } from "../../../ipc/shell/runtime";
import { useActions } from "../../command/dispatch/owner";
import { unavailableText } from "../../command/controls/unavailable";
import type { PageProps, SettingsProps } from "../../command/dispatch/actions";
import { chooseFolder } from "../../computer/folder/choose";
import { useFolderPort } from "../../computer/folder/Folders";
import { foldersPage } from "../../computer/folder/model";
import { AppearancePage } from "./AppearancePage";
import { ClaudePage, type ClaudeProps } from "./ClaudePage";
import { General } from "./General";
import { SupportGroup } from "./SupportGroup";
import { Shortcuts } from "./Shortcuts";

function Claude(props: PageProps) {
  const { actions, facade, settings, snapshot } = props;
  const port = useFolderPort(props);
  const page = foldersPage(snapshot, settings, port.flow, actions);
  const grant = settings.connectors.claude;
  const choice: ClaudeProps["choice"] = {
    enabled: grant?.enabled ?? false,
    folders: grant?.folders ?? [],
    commands: grant?.commands ?? "none",
  };
  const folders = page.folders.map(({ workspaceId, access, name, root }) => ({
    workspaceId,
    access: access.value,
    name,
    root,
  }));
  // The folder page already evaluates the proof for this build and revision.
  const workspaceAvailable =
    choice.folders.length > 0 &&
    choice.folders.every(({ workspaceId }) =>
      page.folders.some(
        (folder) => folder.workspaceId === workspaceId && folder.checked,
      ),
    );
  return (
    <ClaudePage
      choice={choice}
      folders={folders}
      state={
        snapshot.runtime === "ready" && !engineDown(snapshot.engine)
          ? (snapshot.claudeState ?? "unavailable")
          : "unavailable"
      }
      saving={port.flow.busy || !actions.allowed("claude")}
      canTurnOff={actions.allowed("claude", undefined, true)}
      environment={snapshot.environment}
      workspaceAvailable={workspaceAvailable}
      onChange={(next) => {
        void actions.run({
          kind: "claude",
          revision: settings.revision,
          choice: { ...next, folders: [...next.folders] },
        });
      }}
      onAddFolder={() => void chooseFolder(port)}
      onCopySetupCommand={async () => {
        if ((await facade.copyClaudeSetup?.()) !== true)
          throw new Error("Copy refused");
      }}
    />
  );
}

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
            <p className="notice">{unavailableText(configuration)}</p>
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
      ) : snapshot.destination.page === "claude" ? (
        <Claude {...props} />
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
