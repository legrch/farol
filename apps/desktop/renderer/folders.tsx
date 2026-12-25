import { useEffect, useRef, useSyncExternalStore } from "react";
import { atDeadline, wallClock } from "../../../src/pkg/deadline/deadline";
import type {
  ApprovedProductWorkspace,
  ProductConfigurationCommand,
} from "../../../src/pkg/product-settings/contract";
import {
  folderAccessChecked,
  folderDisplayName,
  folderLimitNotice,
} from "../../../src/ui/access";
import { engineDown } from "../../../src/pkg/ipc/runtime";
import { GuidedWorkspaceAccess } from "../../../src/ui/workspace";
import { onboardingFacts } from "../../../src/ui/onboarding";
import {
  everyStepRefusal,
  folderRefusal,
} from "../../../src/ui/renderer/setup-gate";
import type {
  Intent,
  RendererFacade,
  WindowSnapshot,
} from "../../../src/ui/renderer/contract";
import { STOPPED_BY_OWNER } from "../../../src/ui/renderer/cancel";
import { STOP_INTENT } from "../../../src/ui/renderer/command-eligibility";
import { connectRefusal, intention, soleIntent } from "./intents";
import type { PageProps } from "./page";

type FolderSetup = {
  access: GuidedWorkspaceAccess;
  busy: boolean;
  // Of a flow under way that means to have the connection back: whether it still
  // does. The settings may name no runtime then, and he may disconnect all the
  // same.
  resumes?: (() => boolean) | undefined;
  // A folder check stopped the connection and did not put it back.
  stopped?: boolean;
  // The refused start of the Connect beside that word.
  connectRefused?: Intent | null;
  // A flow outlives the page that started it, and the window's snapshot need
  // not change when it ends: a page hears of these fields here.
  subscribe(listener: () => void): () => void;
  revision(): number;
  changed(): void;
};
export const folderSetupByWindow = new WeakMap<RendererFacade, FolderSetup>();

// A folder check that could not be confirmed is read again after this.
const READ_AGAIN_MS = 5_000;

function connected(facade: RendererFacade): boolean {
  const configuration = facade.getSnapshot().configuration;
  return (
    configuration?.status === "ready" &&
    configuration.settings.connectors.secureMcp.runtime !== null
  );
}

function folderSetup(facade: RendererFacade): FolderSetup {
  const known = folderSetupByWindow.get(facade);
  if (known) return known;
  let revision = 0;
  const listeners = new Set<() => void>();
  const made: FolderSetup = {
    access: new GuidedWorkspaceAccess(),
    busy: false,
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    revision: () => revision,
    changed() {
      revision++;
      listeners.forEach((listener) => listener());
    },
  };
  // Once the connection is back, a later stop is not the folder check's. The
  // window hears of it whichever page is open.
  facade.subscribe(() => {
    if (!made.busy && connected(facade)) made.stopped = false;
  });
  folderSetupByWindow.set(facade, made);
  return made;
}

/** Whether a folder flow of this window owes the connection it stopped. */
export function flowResumes(facade: RendererFacade): boolean {
  const flow = folderSetupByWindow.get(facade);
  return flow?.busy === true && flow.resumes?.() === true;
}
/** That, for a page which shows it. */
export function useFlowResumes(facade: RendererFacade): boolean {
  const flow = folderSetup(facade);
  useSyncExternalStore(flow.subscribe, flow.revision);
  return flowResumes(facade);
}

export function Folders(props: PageProps) {
  const { settings, facade, snapshot, actions } = props;
  const folderFlow = folderSetup(facade);
  useSyncExternalStore(folderFlow.subscribe, folderFlow.revision);
  function hold(busy: boolean, resumes?: () => boolean) {
    folderFlow.busy = busy;
    folderFlow.resumes = resumes;
    folderFlow.changed();
  }
  // One folder change: what its flow sends, and whether the owner disconnected
  // this Mac himself. The page then says nothing of a connection left stopped.
  function begins() {
    const stop = () => facade.getSnapshot().intents[STOP_INTENT];
    const before = stop();
    const his = () => (stop() === before ? undefined : stop()?.state);
    let refused = false;
    return {
      resumes: () => his() !== "applied",
      disconnected: () => refused || (his() ?? "refused") !== "refused",
      port: {
        settings: () => {
          const configuration = facade.getSnapshot().configuration;
          return configuration?.status === "ready"
            ? configuration.settings
            : null;
        },
        buildId: () => facade.getSnapshot().buildId ?? "",
        issueCheckId: () => crypto.randomUUID(),
        run: async (command: ProductConfigurationCommand) => {
          const outcome = await actions.runClassified(command);
          // Only the local guards prove no dispatch. A null result after
          // entering the facade can hide an effect and must stay unknown.
          if (outcome.state === "not-sent") return "refused" as const;
          const intent = outcome.result;
          refused ||= intent?.code === STOPPED_BY_OWNER;
          return intent?.state === "applied" || intent?.state === "refused"
            ? intent.state
            : ("unknown" as const);
        },
      },
    };
  }
  async function choose() {
    if (folderFlow.busy || folderFlow.access.requiresReadback()) return;
    const flow = begins();
    hold(true, stillOwed() || connected(facade) ? flow.resumes : undefined);
    try {
      const picking = facade.getSnapshot();
      const initialFacts = onboardingFacts(
        picking.configuration?.status === "ready"
          ? picking.configuration.settings
          : null,
        picking.buildId ?? "",
      );
      const picked = await actions.run({ kind: "computer.choose-workspace" });
      const before = facade.getSnapshot();
      const evidence = before.evidence;
      if (
        picked?.state !== "applied" ||
        before.destination !== picking.destination ||
        evidence === picking.evidence ||
        !soleIntent(picking, before, "computer.choose-workspace") ||
        evidence?.value.kind !== "computer.workspace-pick" ||
        before.configuration?.status !== "ready" ||
        evidence.revision !== before.configuration.settings.revision ||
        before.buildId !== picking.buildId
      )
        return;
      const result = await actions.run({
        kind: "computer.add-workspace",
        selectionId: evidence.value.selectionId,
        access: "read",
      });
      const current = facade.getSnapshot();
      const selection = current.evidence?.value;
      if (
        result?.state !== "applied" ||
        current.destination !== picking.destination ||
        current.evidence === before.evidence ||
        !soleIntent(before, current, "computer.add-workspace") ||
        selection?.kind !== "computer.workspace-selection" ||
        current.configuration?.status !== "ready" ||
        current.evidence?.revision !==
          current.configuration.settings.revision ||
        current.buildId !== before.buildId ||
        !current.configuration.settings.computer.workspaces.some(
          (item) => item.workspaceId === selection.workspaceId,
        )
      )
        return;
      const wasRunning =
        stillOwed() ||
        (picking.configuration?.status === "ready" &&
          picking.configuration.settings.connectors.secureMcp.runtime !== null);
      await folderFlow.access.run(
        flow.port,
        {
          workspaceId: selection.workspaceId,
          includeGitWithCommands: true,
          ...(initialFacts.available &&
          picking.configuration?.status === "ready" &&
          picking.configuration.settings.computer.commands === "workspace" &&
          picking.configuration.settings.computer.filePolicy ===
            "approved-roots-v1" &&
          picking.configuration.settings.computer.workspaces.every(
            (workspace) => workspace.gitHistoryApproved === true,
          )
            ? { commands: "workspace" as const }
            : {}),
          connectWhenConfigured:
            initialFacts.runtimeCurrent &&
            onboardingFacts(
              current.configuration.settings,
              current.buildId ?? "",
            ).connectionIdentity === initialFacts.connectionIdentity,
          ...(initialFacts.runtimeCurrent &&
          picking.configuration?.status === "ready" &&
          picking.configuration.settings.connectors.secureMcp.runtime
            ? {
                previousRuntimeGeneration:
                  picking.configuration.settings.connectors.secureMcp.runtime
                    .runtimeGeneration,
              }
            : {}),
        },
        onboardingFacts(current.configuration.settings, current.buildId ?? ""),
      );
      // From before the pick: adding the folder may itself have stopped it.
      noteStopped(wasRunning && !flow.disconnected());
    } finally {
      hold(false);
    }
  }

  async function remove(workspaceId: string) {
    if (folderFlow.busy) return;
    const before = facade.getSnapshot();
    if (before.configuration?.status !== "ready") return;
    const flow = begins();
    const initialFacts = onboardingFacts(
      before.configuration.settings,
      before.buildId ?? "",
    );
    const previous = before.configuration.settings.computer;
    const expected = {
      ...previous,
      generation: previous.generation + 1,
      workspaces: previous.workspaces.filter(
        (item) => item.workspaceId !== workspaceId,
      ),
    };
    let remaining: string | undefined;
    hold(true, connected(facade) ? flow.resumes : undefined);
    try {
      const result = await actions.run({
        kind: "computer.remove-workspace",
        workspaceId,
      });
      const current = facade.getSnapshot();
      // Follow only this acknowledged removal. A navigation, unknown outcome
      // or any other scope change cannot schedule additional configuration work.
      if (
        result?.state === "applied" &&
        current.destination === before.destination &&
        current.buildId === before.buildId &&
        soleIntent(
          before,
          current,
          "computer.remove-workspace",
          intention("computer.remove-workspace", workspaceId),
        ) &&
        current.configuration?.status === "ready" &&
        JSON.stringify(current.configuration.settings.computer) ===
          JSON.stringify(expected)
      ) {
        remaining =
          current.configuration.settings.computer.workspaces[0]?.workspaceId;
      }
    } finally {
      hold(false);
    }
    // The existing guarded flow checks every retained folder with its saved
    // access/commands, and keeps original unknown effects fenced.
    if (remaining !== undefined) {
      const current = facade.getSnapshot();
      const facts = onboardingFacts(
        current.configuration?.status === "ready"
          ? current.configuration.settings
          : null,
        current.buildId ?? "",
      );
      await update(
        remaining,
        {},
        initialFacts.runtimeCurrent &&
          facts.connectionIdentity === initialFacts.connectionIdentity,
        before.configuration.settings.connectors.secureMcp.runtime
          ?.runtimeGeneration,
        flow,
      );
    }
  }

  async function update(
    workspaceId: string,
    plan: {
      access?: "read" | "write";
      commands?: "none" | "workspace";
      filePolicy?: "approved-roots-v1";
      gitHistoryApproved?: boolean;
    } = {},
    connectWhenConfigured = false,
    previousRuntimeGeneration?: string,
    flow = begins(),
  ) {
    // The flow holds over what is uncertain and over a Stop it could not
    // confirm. Taking access away is sent all the same: Go judges it.
    const reduction: ProductConfigurationCommand | null =
      plan.access === "read"
        ? { kind: "computer.update-access", workspaceId, access: "read" }
        : plan.commands === "none"
          ? { kind: "computer.update-commands", commands: "none" }
          : null;
    if (folderFlow.busy || (!reduction && folderFlow.access.requiresReadback()))
      return;
    let asked = false;
    const wasRunning =
      stillOwed() || connectWhenConfigured || connected(facade);
    hold(true, wasRunning ? flow.resumes : undefined);
    const current = facade.getSnapshot();
    try {
      const computer =
        current.configuration?.status === "ready"
          ? current.configuration.settings.computer
          : null;
      await folderFlow.access.run(
        {
          ...flow.port,
          run: (command) => {
            asked ||= command.kind === reduction?.kind;
            return flow.port.run(command);
          },
        },
        {
          workspaceId,
          includeGitWithCommands: true,
          ...(plan.commands === undefined &&
          computer?.commands === "workspace" &&
          computer.filePolicy === "approved-roots-v1" &&
          computer.workspaces.every(
            (workspace) => workspace.gitHistoryApproved === true,
          )
            ? { commands: "workspace" as const }
            : {}),
          ...plan,
          connectWhenConfigured,
          ...(previousRuntimeGeneration ? { previousRuntimeGeneration } : {}),
        },
        onboardingFacts(
          current.configuration?.status === "ready"
            ? current.configuration.settings
            : null,
          current.buildId ?? "",
        ),
      );
      if (reduction && !asked) await actions.run(reduction);
      noteStopped(wasRunning && !flow.disconnected());
    } finally {
      hold(false);
    }
  }
  function stillOwed() {
    return folderFlow.stopped === true && !connected(facade);
  }
  // The flow restarts only what it stopped itself in the same run, after a
  // check that passed: a connection still down after it stays owed.
  function noteStopped(wasRunning: boolean) {
    folderFlow.stopped = wasRunning && !connected(facade);
    folderFlow.connectRefused = null;
  }
  async function connect() {
    folderFlow.connectRefused = null;
    const result = await actions.run({ kind: "connector.start" });
    // An unknown start says so itself, and is not called a failure here.
    folderFlow.connectRefused = result?.state === "refused" ? result : null;
    folderFlow.changed();
  }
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
  const commandsReady =
    settings.computer.commands === "workspace" &&
    settings.computer.filePolicy === "approved-roots-v1" &&
    settings.computer.workspaces.every(
      (workspace) => workspace.gitHistoryApproved === true,
    );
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
                connectRefusal(folderFlow.connectRefused) ??
                folderRefusal(folderFlow.connectRefused) ??
                "Farol could not connect. Check the folder's access, then Connect again.")
              : "The connection to this Mac was stopped for the folder check and is still stopped."}
          </p>
          <button
            type="button"
            className="text-button"
            disabled={!actions.allowed("connector.start")}
            onClick={() => void connect()}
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
                    void update(workspace.workspaceId, {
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
                  checked={commandsReady}
                  disabled={
                    commandsReady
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
                    void update(workspace.workspaceId, {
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
                      onClick={() => void update(workspace.workspaceId)}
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
                      onClick={() => void update(workspace.workspaceId)}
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
                onClick={() => void remove(workspace.workspaceId)}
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
        onClick={() => void choose()}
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
        !commandsReady && (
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
