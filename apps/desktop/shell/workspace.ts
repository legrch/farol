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
import type { DesktopGoCore } from "../core/host";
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
    | "folderLink"
    | "showOpenDialog"
    | "showMessageBox"
    | "desktopGoCore"
  > &
    Omit<WorkspaceCommandPorts, "showOpenDialog" | "desktopGoCore"> & {
      desktopGoCore: () => DesktopGoCore | null;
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
    }
>;

type Commands = ReturnType<typeof createWorkspaceCommands>;
type Host = ReturnType<typeof createWorkspaceHost>;

export function createShellWorkspace(ports: ShellWorkspacePorts) {
  const { dialog, desktopGoCore } = ports;
  const showOpenDialog: WorkspaceHostPorts["showOpenDialog"] = (
    owner,
    options,
  ) => dialog.showOpenDialog(owner, options);

  let hostCache: Host | null = null;
  const host = (): Host =>
    (hostCache ??= createWorkspaceHost({
      ...ports,
      folderLink: () => desktopGoCore()?.documents ?? null,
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
    pickedWorkspaceFile: (
      ...args: Parameters<Commands["pickedWorkspaceFile"]>
    ) => commands().pickedWorkspaceFile(...args),
    selectedWorkspaceFile: (
      ...args: Parameters<Commands["selectedWorkspaceFile"]>
    ) => commands().selectedWorkspaceFile(...args),
    workspaceReadFailure: (
      ...args: Parameters<Commands["workspaceReadFailure"]>
    ) => commands().workspaceReadFailure(...args),
    codexAgentCheckWorkspace: (
      ...args: Parameters<Commands["codexAgentCheckWorkspace"]>
    ) => commands().codexAgentCheckWorkspace(...args),
    workspaceCommandFailure: (
      ...args: Parameters<Commands["workspaceCommandFailure"]>
    ) => commands().workspaceCommandFailure(...args),
    operationsStore: (): OperationsStore =>
      (log ??= new OperationsStore(() => desktopGoCore()?.operationsLink)),
    openedOperationsStore: (): OperationsStore | undefined => log,
  };
}
