import { discoverExecutables } from "../../host/computer/discovery";
import { createConfigurationComputer } from "./commands";
import { createFolderCommands } from "./folder";
import { createConfigurationHost } from "./host";
import type { ConfigurationAssemblyPorts } from "../composition";

export function assembleComputer(
  ports: ConfigurationAssemblyPorts,
  shared: Pick<
    ConfigurationAssemblyPorts,
    | "configuration"
    | "configurationFailure"
    | "desktopGoCore"
    | "desktopAdmission"
  >,
  connectorRunning: () => boolean,
) {
  const {
    configuration,
    configurationFailure,
    desktopGoCore,
    desktopAdmission,
  } = shared;
  function folderCommands() {
    return (folderCommandsCache ??= createFolderCommands({
      configuration,
      configurationFailure,
      folderLink: () => desktopGoCore()?.documents ?? null,
      authority: ports.desktopAuthority,
      desktopAdmission,
      runtime: ports.runtime,
      selectedWorkspace: ports.selectedWorkspace,
      pickedWorkspaceFile: ports.pickedWorkspaceFile,
      getPreviewedEdit: ports.getPreviewedEdit,
      setPreviewedEdit: ports.setPreviewedEdit,
    }));
  }
  let folderCommandsCache: ReturnType<typeof createFolderCommands> | null =
    null;

  function configurationComputer() {
    return (configurationComputerCache ??= createConfigurationComputer({
      configuration,
      configurationFailure,
      folders: folderCommands(),
      authority: ports.authorityCommands,
    }));
  }
  let configurationComputerCache: ReturnType<
    typeof createConfigurationComputer
  > | null = null;

  function configurationHost() {
    return (configurationHostCache ??= createConfigurationHost({
      configuration,
      desktopGoCore,
      desktopAdmission,
      authorityCommands: ports.authorityCommands,
      connectorRunning,
      configurationFailure,
      selectedCodexExecutable: ports.selectedCodexExecutable,
      e2eCodexExecutable: ports.e2eCodexExecutable,
      reverifyDiscoveredCandidate: ports.reverifyDiscoveredCandidate,
      discoverExecutables,
    }));
  }
  let configurationHostCache: ReturnType<
    typeof createConfigurationHost
  > | null = null;

  function workspaceFiles() {
    return {
      selectedWorkspaceFile: ports.selectedWorkspaceFile,
      workspaceReadFailure: ports.workspaceReadFailure,
    };
  }
  return { configurationComputer, configurationHost, workspaceFiles };
}
