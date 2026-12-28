import { useEffect, useRef, useSyncExternalStore } from "react";
import { atDeadline, wallClock } from "../../../src/pkg/deadline/deadline";
import type { ApprovedProductWorkspace } from "../../../src/pkg/product-settings/contract";
import {
  folderAccessChecked,
  folderDisplayName,
  folderLimitNotice,
} from "../../../src/ui/access";
import { engineDown } from "../../../src/pkg/ipc/runtime";
import {
  everyStepRefusal,
  folderRefusal,
} from "../../../src/ui/renderer/setup-gate";
import type { WindowSnapshot } from "../../../src/ui/renderer/contract";
import type { FolderPort } from "./computer/folder/change";
import { chooseFolder } from "./computer/folder/choose";
import { connectAgain } from "./computer/folder/connect";
import { folderSetup } from "./computer/folder/flow";
import { commandsReady } from "./computer/folder/model";
import { removeFolder } from "./computer/folder/remove";
import { updateFolder } from "./computer/folder/update";
import type { PageProps } from "./page";

// A folder check that could not be confirmed is read again after this.
const READ_AGAIN_MS = 5_000;

export function Folders(props: PageProps) {
  const { settings, facade, snapshot, actions } = props;
  const folderFlow = folderSetup(facade);
  useSyncExternalStore(folderFlow.subscribe, folderFlow.revision);
  const port: FolderPort = {
    flow: folderFlow,
    snapshot: () => facade.getSnapshot(),
    run: (command) => actions.run(command),
    runClassified: (command) => actions.runClassified(command),
  };
  // A check whose record never came is read again once its bound has passed.
  const lapsesAt = folderFlow.access.checkLapsesAt();
  const refresh = useRef(actions.refresh);
  refresh.current = actions.refresh;
  useEffect(() => {
    if (lapsesAt === null) return;
    let shown = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    // The read releases the check by the clock, so it starts when the clock is
    // at the bound: one started a millisecond early would release nothing.
    const cancel = atDeadline(lapsesAt, wallClock, () => void read());
    // Only a read, and again while it released nothing: a failed or overtaken
    // one is not the end of it.
    async function read() {
      await refresh.current().catch(() => null);
      if (shown && folderFlow.access.checkLapsesAt() === lapsesAt)
        timer = setTimeout(read, READ_AGAIN_MS);
    }
    return () => {
      shown = false;
      cancel();
      clearTimeout(timer);
    };
  }, [lapsesAt, folderFlow]);
  // Only the window's own run under way holds what takes access away.
  const running = folderFlow.busy;
  const paused = running || folderFlow.access.requiresReadback();
  const tooMany = folderLimitNotice(settings.computer.workspaces);
  // Each row says why it is paused; with no row the add button has to.
  const blocked =
    settings.computer.workspaces.length === 0 &&
    !folderFlow.busy &&
    !engineDown(snapshot.engine)
      ? actions.computerPauseReason
      : null;
  const ready = commandsReady(settings.computer);
  const leftStopped =
    folderFlow.stopped === true &&
    !paused &&
    !engineDown(snapshot.engine) &&
    settings.connectors.secureMcp.runtime === null;
  return (
    <>
      {folderFlow.access.checkLapsed() && (
        <p className="description" role="status">
          The last folder check was not confirmed. Each folder shows what is
          saved; use Check access where it has not passed.
        </p>
      )}
      {leftStopped && (
        <div className="setup-result" role="alert">
          <p>
            {folderFlow.connectRefused
              ? (everyStepRefusal(folderFlow.connectRefused) ??
                folderRefusal(folderFlow.connectRefused) ??
                "Farol could not connect. Check the folder's access, then Connect again.")
              : "The connection to this Mac was stopped for the folder check and is still stopped."}
          </p>
          <button
            type="button"
            className="text-button"
            disabled={!actions.allowed("connector.start")}
            onClick={() => void connectAgain(port)}
          >
            Connect
          </button>
        </div>
      )}
      <div className="setup-workspaces" aria-label="Approved workspaces">
        {settings.computer.workspaces.map((workspace) => {
          const checked =
            workspaceChecked(snapshot, workspace) &&
            !actions.computerPauseReason;
          return (
            <article
              className="setup-workspace-row"
              key={workspace.workspaceId}
              aria-label={`Workspace ${folderDisplayName(workspace)}`}
            >
              <div className="workspace-row-path">
                <strong>{folderDisplayName(workspace)}</strong>
                <p className="description">{workspace.root}</p>
              </div>
              <label>
                Access
                <select
                  className="field"
                  aria-label={`Access for ${folderDisplayName(workspace)}`}
                  value={workspace.access}
                  disabled={
                    // Read only is all a writable folder offers to change to.
                    workspace.access === "write"
                      ? running ||
                        !actions.allowed(
                          "computer.update-access",
                          workspace.workspaceId,
                          true,
                        )
                      : paused ||
                        !actions.allowed(
                          "computer.update-access",
                          workspace.workspaceId,
                        )
                  }
                  onChange={(event) =>
                    void updateFolder(port, workspace.workspaceId, {
                      access:
                        event.currentTarget.value === "read" ? "read" : "write",
                    })
                  }
                >
                  <option value="read">Read only</option>
                  <option value="write">Read &amp; write</option>
                </select>
              </label>
              <label className="workspace-commands">
                <input
                  type="checkbox"
                  aria-label={`Commands for ${folderDisplayName(workspace)}`}
                  checked={ready}
                  disabled={
                    ready
                      ? running ||
                        !actions.allowed(
                          "computer.update-commands",
                          undefined,
                          true,
                        )
                      : paused ||
                        !actions.allowed("computer.update-commands") ||
                        (settings.computer.filePolicy !== "approved-roots-v1" &&
                          !actions.allowed("computer.update-file-policy"))
                  }
                  onChange={(event) =>
                    void updateFolder(port, workspace.workspaceId, {
                      commands: event.currentTarget.checked
                        ? "workspace"
                        : "none",
                      ...(event.currentTarget.checked
                        ? { filePolicy: "approved-roots-v1" as const }
                        : {}),
                    })
                  }
                />
                Commands
              </label>
              <div className="workspace-row-result" role="status">
                {checked ? (
                  <>
                    <span className="setup-success">✓ Works</span>
                    {/* A saved check can go stale (a disk renumbered or
                        remounted). Re-check measures the folder again; a live
                        connection is stopped and restored around it, a stopped
                        one stays stopped. It never widens access. */}
                    <button
                      type="button"
                      className="text-button"
                      aria-label={`Re-check ${folderDisplayName(workspace)}`}
                      disabled={
                        paused ||
                        !actions.allowed(
                          "computer.verify-workspace",
                          workspace.workspaceId,
                        )
                      }
                      onClick={() =>
                        void updateFolder(port, workspace.workspaceId)
                      }
                    >
                      Re-check
                    </button>
                  </>
                ) : (
                  <>
                    {!engineDown(snapshot.engine) && (
                      <span>
                        {actions.computerPauseReason ??
                          "Workspace access has not passed its check."}
                      </span>
                    )}
                    <button
                      type="button"
                      className="text-button"
                      aria-label={`Check access to ${folderDisplayName(workspace)}`}
                      disabled={
                        paused ||
                        !actions.allowed(
                          "computer.verify-workspace",
                          workspace.workspaceId,
                        )
                      }
                      onClick={() =>
                        void updateFolder(port, workspace.workspaceId)
                      }
                    >
                      Check access
                    </button>
                  </>
                )}
              </div>
              {/* From this folder's own saved check, so it survives other
                  configuration results and each folder shows its own note. */}
              {checked && workspace.accessCheck?.writableByOthers === true && (
                <p className="description workspace-row-note" role="note">
                  Other users of this Mac can change files in this folder.
                </p>
              )}
              <button
                type="button"
                className="text-button"
                disabled={
                  running ||
                  !actions.allowed(
                    "computer.remove-workspace",
                    workspace.workspaceId,
                  )
                }
                onClick={() => void removeFolder(port, workspace.workspaceId)}
              >
                Remove {folderDisplayName(workspace)}
              </button>
            </article>
          );
        })}
      </div>
      {tooMany && (
        <p className="description" role="status">
          {tooMany}
        </p>
      )}
      <button
        type="button"
        className={
          settings.computer.workspaces.length === 0 ? "primary" : "subtle"
        }
        disabled={paused || !actions.allowed("computer.choose-workspace")}
        aria-describedby={blocked ? "workspace-add-blocked" : undefined}
        onClick={() => void chooseFolder(port)}
      >
        {folderFlow.busy ? "Checking workspace…" : "+ Add workspace"}
      </button>
      {blocked && (
        <p className="description" id="workspace-add-blocked">
          {blocked}
        </p>
      )}
      <p className="description">
        Commands lets ChatGPT run Git, tests and builds in approved workspaces,
        including Git history, hooks and your Git configuration. ChatGPT manages
        action confirmations; Farol enforces your approved access. Command
        access is shared by all workspaces.
      </p>
      {settings.computer.commands === "workspace" &&
        settings.computer.filePolicy === "approved-roots-v1" &&
        !ready && (
          <p className="description" role="status">
            Select Commands to enable Git and user settings for the approved
            workspaces.
          </p>
        )}
      {settings.computer.commands === "workspace" &&
        settings.computer.filePolicy !== "approved-roots-v1" && (
          <p className="description" role="status">
            Commands are not enabled by this profile’s earlier access policy.
            Select Commands above to approve command access and check your
            workspaces in one step.
          </p>
        )}
      {settings.computer.commands === "verification" && (
        <p className="description">
          This profile currently allows Git checks only. Select Commands to
          allow workspace commands.
        </p>
      )}
      {settings.computer.workspaces.length === 0 && (
        <p className="description">Add a workspace to continue.</p>
      )}
    </>
  );
}
// Draft admission binds presentation to the exact Computer scope. Local
// selection is never a Computer grant or a replacement for the host guards.
function workspaceChecked(
  snapshot: WindowSnapshot,
  workspace: ApprovedProductWorkspace,
) {
  return (
    snapshot.status === "current" &&
    snapshot.runtime === "ready" &&
    snapshot.configuration?.status === "ready" &&
    !snapshot.configuration.settings.setup.computer.outcomeUnknown &&
    Boolean(
      snapshot.buildId &&
      folderAccessChecked(
        snapshot.configuration.settings,
        workspace,
        snapshot.buildId,
      ),
    )
  );
}
