import type { createVerificationWorkspaceAction } from "../../../src/apps/desktop/verification";
import type { WorkspaceReader } from "../chat/workspace";
import type { ConfigurationAssemblyPorts } from "../configuration/assembly";
import type { createInstalledUpdateHost } from "../update/host";
import type { createShellWorkspace } from "../shell/workspace";
import type { TaskAssemblyPorts } from "../task/assembly";

// The module classes and functions the composition is lent. Application code
// does not import module internals, so the entry point imports them and hands
// them over; the types come from the ports that consume them.

type Updates = Parameters<typeof createInstalledUpdateHost>[0];

export type DesktopWorkspace = Parameters<
  typeof createVerificationWorkspaceAction
>[0] &
  WorkspaceReader &
  TaskAssemblyPorts["nativeWorkspace"] &
  Parameters<typeof createShellWorkspace>[0]["nativeWorkspace"];

export type DesktopParts = Readonly<
  Pick<TaskAssemblyPorts, "CancelAgentAssignment" | "AcknowledgeAgentResult"> &
    Pick<
      ConfigurationAssemblyPorts,
      | "SharedCodexProxyHost"
      | "ReadCodexModelCatalogue"
      | "PhysicalCodexHandoffAuthority"
      | "exactProject"
      | "ownerComputerConsentDigest"
    > & {
      CodexNativeAgentHost: TaskAssemblyPorts["CodexNativeAgentHost"] &
        ConfigurationAssemblyPorts["CodexNativeAgentHost"];
      PrivateAssignmentStore: TaskAssemblyPorts["PrivateAssignmentStore"] &
        ConfigurationAssemblyPorts["PrivateAssignmentStore"];
      createNativeWorkspace: (helperPath: () => string) => DesktopWorkspace;
      createDesktopHelperLifetime: Updates["createHelperLifetime"];
      announceDrainedQuit: () => boolean;
      updateIdleCheckMs: number;
    }
>;
