import type {
  BrowserWindow,
  MessageBoxOptions,
  OpenDialogOptions,
} from "electron";
import {
  createWorkspaceCommands,
  type WorkspaceCommandPorts,
} from "../configuration/files";
import {
  createWorkspaceHost,
  type WorkspaceHostPorts,
} from "../configuration/workspace";
import { OperationsStore } from "../operations/store";

// What the rest of the process asks of the owner's workspace and of the
// operations log: the folder and file dialogs, the workspace commands and the
// one log writer. Each owner is built on its first use, so this can be created
// before main has declared everything a port reads. The commands and the
// folder rules themselves live in apps/desktop/configuration.

export type ShellWorkspacePorts = Readonly<
  Omit<
    WorkspaceHostPorts,
    | "authorityTransitions"
    | "desktopAdmission"
    | "showOpenDialog"
    | "showMessageBox"
  > &
    Omit<WorkspaceCommandPorts, "showOpenDialog" | "configuration"> & {
      authorityTransitions: () => WorkspaceHostPorts["authorityTransitions"];
      desktopAdmission: () => WorkspaceHostPorts["desktopAdmission"];
      dialog: Readonly<{
        showOpenDialog: (
          window: BrowserWindow,
          options: OpenDialogOptions,
        ) => Promise<Readonly<{ canceled: boolean; filePaths: string[] }>>;
        showMessageBox: (
          window: BrowserWindow,
          options: MessageBoxOptions,
        ) => Promise<Readonly<{ response: number }>>;
      }>;
      operationsDirectory: () => string;
    }
>;

type Commands = ReturnType<typeof createWorkspaceCommands>;
type Host = ReturnType<typeof createWorkspaceHost>;

export function createShellWorkspace(ports: ShellWorkspacePorts) {
  const { dialog, operationsDirectory } = ports;
  const showOpenDialog: WorkspaceHostPorts["showOpenDialog"] = (
    owner,
    options,
  ) => dialog.showOpenDialog(owner, options);

  let hostCache: Host | null = null;
  const host = (): Host =>
    (hostCache ??= createWorkspaceHost({
      ...ports,
      authorityTransitions: ports.authorityTransitions(),
      desktopAdmission: ports.desktopAdmission(),
      showOpenDialog,
      showMessageBox: (owner, options) => dialog.showMessageBox(owner, options),
    }));
  let commandsCache: Commands | null = null;
  const commands = (): Commands =>
    (commandsCache ??= createWorkspaceCommands({ ...ports, showOpenDialog }));
  // Opened on the first record, never by Quit: it asks only for a log that
  // already exists. A failed open is not cached.
  let log: OperationsStore | undefined;

  return {
    measuredRootIdentity: (...args: Parameters<Host["measuredRootIdentity"]>) =>
      host().measuredRootIdentity(...args),
    withdrawDriftedWorkspaceChecksAtLaunch: () =>
      host().withdrawDriftedWorkspaceChecksAtLaunch(),
    selectedWorkspace: () => host().selectedWorkspace(),
    reverifyDiscoveredCandidate: (
      ...args: Parameters<Host["reverifyDiscoveredCandidate"]>
    ) => host().reverifyDiscoveredCandidate(...args),
    verifiedProductWorkspace: (
      ...args: Parameters<Commands["verifiedProductWorkspace"]>
    ) => commands().verifiedProductWorkspace(...args),
    selectedWorkspaceFile: (
      ...args: Parameters<Commands["selectedWorkspaceFile"]>
    ) => commands().selectedWorkspaceFile(...args),
    workspaceReadFailure: (
      ...args: Parameters<Commands["workspaceReadFailure"]>
    ) => commands().workspaceReadFailure(...args),
    codexAgentCheckWorkspace: (
      ...args: Parameters<Commands["codexAgentCheckWorkspace"]>
    ) => commands().codexAgentCheckWorkspace(...args),
    inspectOwnerWorkspace: (
      ...args: Parameters<Commands["inspectOwnerWorkspace"]>
    ) => commands().inspectOwnerWorkspace(...args),
    listOwnerWorkspace: (...args: Parameters<Commands["listOwnerWorkspace"]>) =>
      commands().listOwnerWorkspace(...args),
    workspaceCommandFailure: (
      ...args: Parameters<Commands["workspaceCommandFailure"]>
    ) => commands().workspaceCommandFailure(...args),
    workspaceMutationFailure: (
      ...args: Parameters<Commands["workspaceMutationFailure"]>
    ) => commands().workspaceMutationFailure(...args),
    goWorkspaceEditResult: (
      ...args: Parameters<Commands["goWorkspaceEditResult"]>
    ) => commands().goWorkspaceEditResult(...args),
    operationsStore: (): OperationsStore =>
      (log ??= new OperationsStore(operationsDirectory())),
    openedOperationsStore: (): OperationsStore | undefined => log,
  };
}
