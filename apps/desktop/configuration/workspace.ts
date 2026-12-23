import { lstat, realpath } from "node:fs/promises";
import path from "node:path";
import type {
  BrowserWindow,
  MessageBoxOptions,
  OpenDialogOptions,
} from "electron";
import type { AuthorityTransitionReservation } from "../host/transition";
import type {
  DiscoveryCandidate,
  DiscoveryResult,
  ExecutableKind,
} from "../host/discovery";
import {
  UNTRUSTED_CANDIDATE_DIALOG,
  reverifyDiscoveredCandidate as reverifyDiscoveredCandidateImpl,
  untrustedCandidateDialogDecision,
  type ConfirmUntrustedCandidate,
} from "../update/reverify";
import type { SecureMcpConnectorRuntime } from "../connector/remote";
import type { WorkspaceRootIdentity } from "../../../src/pkg/product-settings/contract";
import type { DesktopAdmission } from "../host/admission";
import {
  askFolderWithdrawal,
  folderFacts,
  type FolderLink,
  type SelectedWorkspace,
} from "./folder";

// The workspace folder the owner chooses, its measured identity, and the launch
// check of the saved folders. Go makes that check and withdraws what it finds
// gone; this holds the authority reservation across the whole call, and never
// retries or reinterprets a failed withdrawal: it reports that the caller must
// not resume. Main keeps every owner; each `let` there is a late getter here,
// so a value is read at the moment it is needed, never at the moment this is
// built.

export type WorkspaceHostPorts = Readonly<{
  folderLink: () => FolderLink | null;
  authorityTransitions: Pick<AuthorityTransitionReservation, "withReservation">;
  desktopAdmission: Pick<DesktopAdmission, "occupied" | "closed">;
  codexAgentOperationActive: () => boolean;
  secureMcpConnectorRuntime: () => Pick<
    SecureMcpConnectorRuntime,
    "isRunning"
  > | null;
  window: () => BrowserWindow | null;
  showOpenDialog: (
    window: BrowserWindow,
    options: OpenDialogOptions,
  ) => Promise<Readonly<{ canceled: boolean; filePaths: string[] }>>;
  showMessageBox: (
    window: BrowserWindow,
    options: MessageBoxOptions,
  ) => Promise<Readonly<{ response: number }>>;
  discoverExecutables: (kind: ExecutableKind) => Promise<DiscoveryResult>;
  env: Readonly<Record<string, string | undefined>>;
}>;

export function createWorkspaceHost(ports: WorkspaceHostPorts) {
  const {
    folderLink,
    authorityTransitions,
    window,
    showOpenDialog,
    showMessageBox,
    discoverExecutables,
    env,
  } = ports;

  // The device and inode a folder has now, so its approval can refuse another
  // object that later takes the same path.
  async function measuredRootIdentity(
    root: string,
  ): Promise<WorkspaceRootIdentity | null> {
    try {
      const measured = await lstat(root, { bigint: true });
      return measured.isDirectory()
        ? { device: String(measured.dev), inode: String(measured.ino) }
        : null;
    } catch {
      return null;
    }
  }

  // Returns false when a vanished folder could not be withdrawn, or nothing
  // says it was: the caller must then not resume.
  async function withdrawDriftedWorkspaceChecksAtLaunch(): Promise<boolean> {
    let drifted = 0;
    let settled = false;
    let withdrawn = false;
    let code: string | null = null;
    // The window and Settings IPC are already open. Hold the authority
    // reservation across the WHOLE scan, so a manual Connect or Agent
    // admission cannot start with the stale grant meanwhile.
    const reserved = await authorityTransitions.withReservation(
      "authority-change",
      async () => {
        const link = folderLink();
        if (!link) {
          code = "SETTINGS_UNAVAILABLE";
          return;
        }
        const reply = await askFolderWithdrawal(link, folderFacts(ports));
        const answer = reply.answer;
        if (!answer) {
          code = reply.code ?? "SETTINGS_WRITE_FAILED";
          return;
        }
        for (const drift of answer.drifts)
          console.warn(
            `FAROL_WORKSPACE_ROOT_OBSERVED:${JSON.stringify({ drift })}`,
          );
        drifted = answer.vanished;
        settled = answer.settled;
        withdrawn = answer.withdrawn;
        code = answer.code ?? null;
      },
    );
    // A competing authority change owns this moment; do not resume on top of
    // an unmeasured grant. The owner's own operation proceeds as before.
    if (!reserved.admitted) code = "AUTHORITY_CHANGE_IN_PROGRESS";
    if (drifted > 0 || code !== null)
      console.warn(
        "FAROL_WORKSPACE_ROOT_DRIFT:" +
          JSON.stringify({
            workspaces: drifted,
            withdrawn,
            ...(code ? { code } : {}),
          }),
      );
    return reserved.admitted && settled;
  }

  async function selectedWorkspace(): Promise<
    SelectedWorkspace | "cancelled" | "invalid"
  > {
    if (env.FAROL_E2E === "1" && env.FAROL_E2E_CANCEL_WORKSPACE_PICKER === "1")
      return "cancelled";
    let selected: string | undefined;
    const testRoot =
      env.FAROL_E2E === "1" ? env.FAROL_E2E_WORKSPACE_ROOT : undefined;
    if (testRoot) {
      selected = testRoot;
    } else {
      const owner = window();
      if (!owner) return "invalid";
      const result = await showOpenDialog(owner, {
        title: "Choose a workspace",
        buttonLabel: "Add Workspace",
        properties: ["openDirectory"],
        securityScopedBookmarks: false,
      });
      if (result.canceled || result.filePaths.length !== 1) return "cancelled";
      selected = result.filePaths[0];
    }
    if (!selected || !path.isAbsolute(selected)) return "invalid";
    try {
      const listed = await lstat(selected);
      if (!listed.isDirectory() || listed.isSymbolicLink()) return "invalid";
      const root = await realpath(selected);
      if (!path.isAbsolute(root)) return "invalid";
      const rootIdentity = await measuredRootIdentity(root);
      if (!rootIdentity) return "invalid";
      return { root, label: path.basename(root) || root, rootIdentity };
    } catch {
      return "invalid";
    }
  }

  // A renderer-chosen discovery candidate is never trusted at face value: the
  // main process re-runs discovery itself and only accepts a path that is
  // still a current, non-refused candidate before handing it to the existing
  // execution probes (`verifyCodexExecutable` / `verifyTunnelClientExecutable`,
  // which remain the sole authority on whether a path may actually run). This
  // closes the gap between "the owner clicked a card that was true a moment
  // ago" and "this exact path is still what discovery would offer right now".
  //
  // The decision logic itself lives in `update/reverify.ts`,
  // injectable and unit-tested there; this wrapper supplies the real
  // discovery function and the real owner-facing confirmation dialog.
  async function reverifyDiscoveredCandidate(
    kind: "codex" | "tunnel-client",
    requestedPath: string,
  ): Promise<DiscoveryCandidate | "stale" | "declined"> {
    return reverifyDiscoveredCandidateImpl(kind, requestedPath, {
      discover: (discoverKind) => discoverExecutables(discoverKind),
      // Resolved lazily: the helper reads this only after discovery has
      // finished, so it asks about the window that exists at that moment. A
      // window destroyed while discovery ran yields null here, and a missing
      // window can never confirm an untrusted candidate.
      get confirm(): ConfirmUntrustedCandidate | null {
        const owner = window();
        if (!owner || owner.isDestroyed()) return null;
        return async ({ kind: dialogKind, path }) => {
          const { response } = await showMessageBox(owner, {
            type: "warning",
            buttons: [...UNTRUSTED_CANDIDATE_DIALOG.buttons],
            defaultId: UNTRUSTED_CANDIDATE_DIALOG.defaultId,
            cancelId: UNTRUSTED_CANDIDATE_DIALOG.cancelId,
            message:
              dialogKind === "codex"
                ? "Use a Codex that is not confirmed as signed by OpenAI?"
                : "Use a tunnel-client that does not match the reviewed build?",
            detail: `${path}\n\nFarol could not confirm where this file came from. Continue only if you placed it there yourself.`,
          });
          return untrustedCandidateDialogDecision(response);
        };
      },
    });
  }

  return {
    measuredRootIdentity,
    withdrawDriftedWorkspaceChecksAtLaunch,
    selectedWorkspace,
    reverifyDiscoveredCandidate,
  };
}
