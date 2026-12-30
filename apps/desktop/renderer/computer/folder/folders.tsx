import { useSyncExternalStore } from "react";
import type { PageProps } from "../../command/dispatch/actions";
import type { FolderPort } from "./change";
import { chooseFolder } from "./choose";
import { connectAgain } from "./connect";
import { folderSetup } from "./flow";
import { foldersPage } from "./model";
import { removeFolder } from "./remove";
import { FolderRow } from "./row";
import { updateFolder } from "./update";

export function Folders({ settings, facade, snapshot, actions }: PageProps) {
  const flow = folderSetup(facade);
  useSyncExternalStore(flow.subscribe, flow.revision);
  const port: FolderPort = {
    flow,
    rendered: snapshot,
    snapshot: () => facade.getSnapshot(),
    refresh: () => facade.refresh(),
    run: (command) => actions.run(command),
    runClassified: (command) => actions.runClassified(command),
  };
  const page = foldersPage(snapshot, settings, flow, actions);
  const { commands, add } = page;
  const none = page.folders.length === 0;
  return (
    <>
      {page.leftStopped && (
        <div className="setup-result" role="alert">
          <p>{page.leftStopped.said}</p>
          <button
            type="button"
            className="text-button"
            disabled={page.leftStopped.connect !== null}
            onClick={() => void connectAgain(port)}
          >
            Connect
          </button>
        </div>
      )}
      <div className="setup-workspaces" aria-label="Approved workspaces">
        {page.folders.map((folder) => (
          <FolderRow
            key={folder.workspaceId}
            folder={folder}
            commands={commands}
            onUpdate={(plan) =>
              void updateFolder(port, folder.workspaceId, plan)
            }
            onRemove={() => void removeFolder(port, folder.workspaceId)}
          />
        ))}
      </div>
      {page.tooMany && (
        <p className="description" role="status">
          {page.tooMany}
        </p>
      )}
      <button
        type="button"
        className={none ? "primary" : "subtle"}
        disabled={add.held !== null}
        aria-describedby={add.blocked ? "workspace-add-blocked" : undefined}
        onClick={() => void chooseFolder(port)}
      >
        {add.running ? "Checking workspace…" : "+ Add workspace"}
      </button>
      {add.blocked && (
        <p className="description" id="workspace-add-blocked">
          {add.blocked}
        </p>
      )}
      {commands.note === "full" ? (
        <p className="description">
          Full command access is on: ChatGPT can run any command on this Mac,
          with network access.{" "}
          <button
            type="button"
            className="text-button"
            disabled={commands.held !== null}
            onClick={() =>
              void actions.run({
                kind: "computer.update-commands",
                commands: "none",
              })
            }
          >
            Withdraw command access
          </button>
        </p>
      ) : (
        <p className="description">
          Commands lets ChatGPT run Git, tests and builds in approved
          workspaces, including Git history, hooks and your Git configuration.
          ChatGPT manages action confirmations; Farol enforces your approved
          access. Command access is shared by all workspaces.
        </p>
      )}
      {page.commandsUnavailable && (
        <p className="description" role="status">
          {page.commandsUnavailable}
        </p>
      )}
      {commands.note === "select" && (
        <p className="description" role="status">
          Select Commands to enable Git and user settings for the approved
          workspaces.
        </p>
      )}
      {commands.note === "earlier-policy" && (
        <p className="description" role="status">
          Commands are not enabled by this profile’s earlier access policy.
          Select Commands above to approve command access and check your
          workspaces in one step.
        </p>
      )}
      {commands.note === "git-only" && (
        <p className="description">
          This profile currently allows Git checks only. Select Commands to
          allow workspace commands.
        </p>
      )}
      {none && <p className="description">Add a workspace to continue.</p>}
    </>
  );
}
