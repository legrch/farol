import { useRef, useState, useSyncExternalStore } from "react";
import type { PageProps } from "../../command/dispatch/actions";
import { Overlay } from "../../kit/Overlay";
import type { FolderPort } from "./change";
import { chooseFolder } from "./choose";
import { connectAgain } from "./connect";
import { folderSetup } from "./flow";
import { foldersPage } from "./model";
import { removeFolder } from "./remove";
import { FolderRow } from "./FolderRow";
import { updateFolder } from "./update";

const stopNotice =
  "Off blocks new commands and asks running commands to stop. Detached processes may continue. Inspect any unconfirmed stop.";

const levels = {
  none: "Off",
  workspace: "Workspace only",
  full: "Full access",
};

export function useFolderPort({
  facade,
  snapshot,
  actions,
}: PageProps): FolderPort {
  const flow = folderSetup(facade);
  useSyncExternalStore(flow.subscribe, flow.revision);
  return {
    flow,
    rendered: snapshot,
    snapshot: () => facade.getSnapshot(),
    refresh: () => facade.refresh(),
    run: (command) => actions.run(command),
    runClassified: (command) => actions.runClassified(command),
  };
}

export function Folders(props: PageProps) {
  const { settings, snapshot, actions } = props;
  const port = useFolderPort(props);
  const { flow } = port;
  const page = foldersPage(snapshot, settings, flow, actions);
  const { commands, add } = page;
  const none = page.folders.length === 0;
  const [pending, setPending] = useState<{
    port: FolderPort;
    workspaceId: string;
  } | null>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  const close = () => setPending(null);
  const available = commands.choices.filter(
    ({ level, held }) => level !== commands.value && held === null,
  );
  function choose(value: string) {
    const choice = available.find(({ level }) => level === value);
    if (!choice) return;
    if (
      choice.level === "none" &&
      (commands.note === "unconfirmed" || commands.value === "full" || none)
    ) {
      void actions.run({ kind: "computer.update-commands", commands: "none" });
      return;
    }
    const workspaceId = page.folders[0]?.workspaceId;
    if (!workspaceId) return;
    // Keep the scope the owner saw even if a new snapshot arrives before confirmation.
    if (choice.level === "full") setPending({ port, workspaceId });
    else
      void updateFolder(
        port,
        workspaceId,
        choice.level === "workspace"
          ? { commands: "workspace", filePolicy: "approved-roots-v1" }
          : { commands: "none" },
      );
  }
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
      <label className="walkthrough-actions">
        Commands
        <select
          className="field"
          aria-label="Commands"
          value={commands.value}
          disabled={!available.length}
          onChange={(event) => choose(event.currentTarget.value)}
        >
          {!commands.choices.some(({ level }) => level === commands.value) && (
            <option disabled value={commands.value}>
              {commands.value
                ? levels[commands.value]
                : commands.note === "git-only"
                  ? "Git checks only"
                  : "Choose access"}
            </option>
          )}
          {commands.choices.map(({ level, held }) => (
            <option key={level} value={level} disabled={held !== null}>
              {levels[level]}
            </option>
          ))}
        </select>
      </label>
      {pending && (
        <Overlay
          title="Allow full access?"
          initialFocus={cancel}
          onClose={close}
          showClose={false}
        >
          <p>
            Commands run as you without a sandbox, even outside approved
            folders. ChatGPT can read and change anything you can, including
            over the network. {stopNotice}
          </p>
          <div className="walkthrough-actions">
            <button
              type="button"
              ref={cancel}
              className="subtle"
              onClick={close}
            >
              Cancel
            </button>
            <button
              type="button"
              className="primary"
              disabled={!available.some(({ level }) => level === "full")}
              onClick={() => {
                close();
                void updateFolder(pending.port, pending.workspaceId, {
                  commands: "full",
                });
              }}
            >
              Allow full access
            </button>
          </div>
        </Overlay>
      )}
      {commands.note === "unconfirmed" ? (
        <p className="description" role="status">
          Command access is unconfirmed.
        </p>
      ) : commands.note === "full" ? (
        <p className="description">Full access is on. {stopNotice}</p>
      ) : (
        <p className="description">
          Workspace only lets ChatGPT run any installed program without network
          access, including Git history, hooks and your Git configuration.
          Programs can write only in approved writable workspaces and private
          temporary storage.
        </p>
      )}
      {page.commandsUnavailable && (
        <p className="description" role="status">
          {page.commandsUnavailable}
        </p>
      )}
      {commands.note === "select" && (
        <p className="description" role="status">
          Choose Workspace only to enable Git and your settings in all
          workspaces.
        </p>
      )}
      {commands.note === "earlier-policy" && (
        <p className="description" role="status">
          This profile uses an earlier policy. Choose Workspace only to approve
          and check your workspaces.
        </p>
      )}
      {commands.note === "git-only" && (
        <p className="description">
          This profile currently allows Git checks only.
        </p>
      )}
      {none && <p className="description">Add a workspace to continue.</p>}
    </>
  );
}
