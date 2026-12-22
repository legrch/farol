import "../../../apps/desktop/bridge/e2e-window-bootstrap.ts";
import { composeDesktopHost } from "../../../apps/desktop/boot/host";
import {
  readCompiledDeclarations,
  readDesktopEnvironment,
} from "../../../apps/desktop/host/environment";
import { AcknowledgeAgentResult } from "../../modules/agent/app/service/acknowledge-agent-result";
import { CancelAgentAssignment } from "../../modules/agent/app/service/cancel-agent-assignment";
import { CodexNativeAgentHost } from "../../modules/agent/infra/native/codex-native-agent-host";
import { PrivateAssignmentStore } from "../../modules/agent/infra/repo/private-assignment-store";
import { PersistentChatGptHandoff } from "../../modules/chat/app/service/persistent-chatgpt-handoff";
import { exactProject } from "../../modules/chat/app/service/persistent-codex-handoff";
import { ReadCodexModelCatalogue } from "../../modules/chat/app/service/read-codex-model-catalogue";
import { buildHostCompactionHandoff } from "../../modules/chat/infra/client/host-compaction-codec";
import { PhysicalCodexHandoffAuthority } from "../../modules/chat/infra/native/physical-codex-handoff-authority";
import { Sha256SavedChatDigester } from "../../modules/chat/infra/native/sha256-saved-chat-digester";
import { SharedCodexProxyHost } from "../../modules/chat/infra/native/shared-codex-proxy-host";
import { PrivateSavedChatJournal } from "../../modules/chat/infra/repo/private-saved-chat-journal";
import { clearAndConfirmOriginalConnectorVerificationReceipt } from "../../modules/computer/infra/mcp/connector-verification-receipt";
import { clearConnectorVerificationReceipt } from "../../modules/computer/infra/mcp/connector-verification-receipt";
import {
  DEV_MCP_PROOF_ALLOWED_PATH,
  DEV_MCP_PROOF_DENIED_PATH,
  claimDevMcpProofAttempt,
  createDevMcpProofFixture,
  readDevMcpProofPreparation,
  readDevMcpProofReceipt,
  writeDevMcpProofPreparation,
} from "../../modules/computer/infra/mcp/dev-mcp-proof";
import { PrivateExecutionFence } from "../../modules/computer/infra/mcp/execution-fence";
import { PrivateMcpLifecycle } from "../../modules/computer/infra/mcp/private-mcp-lifecycle";
import {
  NativeReadonlyWorkspace,
  SAFE_OPEN_HELPER,
} from "../../modules/computer/infra/native/native-readonly-workspace";
import { discoverWorkspaceGitMetadata } from "../../modules/computer/infra/native/native-verification-command";
import { ownerComputerConsentDigest } from "../../modules/computer/infra/repo/owner-computer-consent";
import { UPDATE_IDLE_CHECK_MS } from "../../modules/release/app/installed-updater";
import {
  announceDrainedQuit,
  createDesktopHelperLifetime,
} from "../../modules/release/infra/native/desktop-helper-lifetime";
import { app } from "electron";
import { guardDiagnosticPipes } from "../../../apps/desktop/host/pipes";

// The process entry: the pipes are guarded, the build identity and profile are
// read, the host is composed with the module classes application code does not
// import, and the single-instance lock decides what runs. A failure thrown here
// reaches desktop-entry, which reports it and exits.

guardDiagnosticPipes([process.stdout, process.stderr]);
const directory = __dirname;
const declarations = readCompiledDeclarations();
const environment = readDesktopEnvironment({ directory, app, process });

const host = composeDesktopHost({
  directory,
  declarations,
  environment,
  parts: {
    createNativeWorkspace: (helperPath) =>
      new NativeReadonlyWorkspace({
        get helperPath() {
          return helperPath();
        },
        helper: SAFE_OPEN_HELPER,
      }),
    createComputerLifecycle: (secureMcpLaunch) =>
      new PrivateMcpLifecycle(secureMcpLaunch),
    createExecutionFence: (root) => new PrivateExecutionFence({ root }),
    createSavedChatHandoff: (root, canonical, browser, approve) =>
      new PersistentChatGptHandoff(
        new PrivateSavedChatJournal(root, canonical),
        browser,
        new Sha256SavedChatDigester(),
        canonical,
        approve,
      ),
    createDesktopHelperLifetime,
    announceDrainedQuit: () => announceDrainedQuit(),
    updateIdleCheckMs: UPDATE_IDLE_CHECK_MS,
    CodexNativeAgentHost,
    PrivateAssignmentStore,
    CancelAgentAssignment,
    AcknowledgeAgentResult,
    SharedCodexProxyHost,
    ReadCodexModelCatalogue,
    PhysicalCodexHandoffAuthority,
    exactProject,
    buildHostCompactionHandoff,
    ownerComputerConsentDigest,
    clearConnectorVerificationReceipt,
    clearAndConfirmOriginalConnectorVerificationReceipt,
    discoverWorkspaceGitMetadata,
    DEV_MCP_PROOF_ALLOWED_PATH,
    DEV_MCP_PROOF_DENIED_PATH,
    claimDevMcpProofAttempt,
    createDevMcpProofFixture,
    readDevMcpProofPreparation,
    readDevMcpProofReceipt,
    writeDevMcpProofPreparation,
  },
});

host.run(app.requestSingleInstanceLock(environment.instanceRequest));
