import type { createVerificationWorkspaceAction } from "../../../src/apps/desktop/verification";
import type { WorkspaceReader } from "../chat/workspace";
import type { ConfigurationAssemblyPorts } from "../configuration/assembly";
import type { assembleConnector } from "../connector/assembly";
import type { createContextFixture } from "../dev/fixture";
import type { startGoCore } from "../core/start";
import type { createInstalledUpdateHost } from "../update/host";
import type { createBridge } from "../runtime/bridge";
import type { createShellWorkspace } from "../shell/workspace";
import type { TaskAssemblyPorts } from "../task/assembly";

// The module classes and functions the composition is lent. Application code
// does not import module internals, so the entry point imports them and hands
// them over; the types come from the ports that consume them.

type Connector = Parameters<typeof assembleConnector>[0];
type Updates = Parameters<typeof createInstalledUpdateHost>[0];

export type DesktopWorkspace = Parameters<
  typeof createVerificationWorkspaceAction
>[0] &
  WorkspaceReader &
  TaskAssemblyPorts["nativeWorkspace"] &
  ConfigurationAssemblyPorts["nativeWorkspace"] &
  Parameters<typeof createShellWorkspace>[0]["nativeWorkspace"];

export type DesktopComputerLifecycle = ReturnType<
  Connector["createLifecycle"]
> &
  ReturnType<Parameters<typeof startGoCore>[0]["computerMcpLifecycle"]> &
  Readonly<{ hasInterruptedShellHistory: boolean }>;

export type DesktopParts = Readonly<
  Pick<
    TaskAssemblyPorts,
    "CancelAgentAssignment" | "AcknowledgeAgentResult" | "createExecutionFence"
  > &
    Pick<
      ConfigurationAssemblyPorts,
      | "SharedCodexProxyHost"
      | "ReadCodexModelCatalogue"
      | "PhysicalCodexHandoffAuthority"
      | "exactProject"
      | "ownerComputerConsentDigest"
      | "clearAndConfirmOriginalConnectorVerificationReceipt"
      | "clearConnectorVerificationReceipt"
      | "discoverWorkspaceGitMetadata"
      | "DEV_MCP_PROOF_ALLOWED_PATH"
      | "DEV_MCP_PROOF_DENIED_PATH"
      | "claimDevMcpProofAttempt"
      | "createDevMcpProofFixture"
      | "readDevMcpProofPreparation"
      | "readDevMcpProofReceipt"
      | "writeDevMcpProofPreparation"
    > &
    Pick<
      Parameters<typeof createContextFixture>[0],
      "buildHostCompactionHandoff"
    > &
    Pick<Parameters<typeof createBridge>[0], "createSavedChatHandoff"> & {
      CodexNativeAgentHost: TaskAssemblyPorts["CodexNativeAgentHost"] &
        ConfigurationAssemblyPorts["CodexNativeAgentHost"];
      PrivateAssignmentStore: TaskAssemblyPorts["PrivateAssignmentStore"] &
        ConfigurationAssemblyPorts["PrivateAssignmentStore"];
      createNativeWorkspace: (helperPath: () => string) => DesktopWorkspace;
      createComputerLifecycle: (
        secureMcpLaunch: Parameters<Connector["createLifecycle"]>[0],
      ) => DesktopComputerLifecycle;
      createDesktopHelperLifetime: Updates["createHelperLifetime"];
      announceDrainedQuit: () => boolean;
      updateIdleCheckMs: number;
    }
>;
