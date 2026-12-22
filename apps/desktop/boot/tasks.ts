import { app, dialog } from "electron";
import path from "node:path";
import { discoverExecutables } from "../../../src/apps/desktop/executable-discovery";
import { workspaceCheckEvidence } from "../../../src/apps/desktop/product-configuration";
import { createVerificationWorkspaceAction } from "../../../src/apps/desktop/verification";
import type { DesktopAdmission } from "../host/admission";
import { createShellWorkspace } from "../shell/workspace";
import { assembleTasks, type TaskAssemblyPorts } from "../task/assembly";
import type { DesktopBase } from "./base";

// The workspace adapter, the task state and its hosts, and the owner's
// workspace commands. Everything named in `later` is built after this step and
// read only when a call runs.

export type TaskStepPorts = Pick<
  TaskAssemblyPorts,
  | "callerRelay"
  | "applyLayout"
  | "publishLayout"
  | "focusForLayoutAfterRendererCommit"
  | "publishTaskSurfaceStatus"
  | "chatGptWindowPresentationOption"
  | "liveChatGptSurfaceFactory"
  | "codexHostRuntimeRoot"
  | "codexHostProcessHomePath"
  | "codexHostHomeOption"
> &
  Readonly<{
    desktopAdmission: () => DesktopAdmission;
    /** The directory the installed update host says resources are read from. */
    resourceDirectory: () => string;
  }>;

export function composeTasks(base: DesktopBase, later: TaskStepPorts) {
  const { cells, parts } = base;
  const {
    buildIdentity,
    runtimeEnvironment,
    activeDesktopIdentity,
    displayProductName,
    statePaths,
    demoMode,
    expectedTasks,
  } = base.environment;
  const nativeWorkspace = parts.createNativeWorkspace(() =>
    path.join(later.resourceDirectory(), "computer-safe-open.py"),
  );
  const verificationWorkspaceAction =
    createVerificationWorkspaceAction(nativeWorkspace);
  // The task state and its hosts; see apps/desktop/task/assembly.ts.
  const tasks = assembleTasks({
    taskState: cells.taskState,
    agent: cells.agent,
    userData: () => app.getPath("userData"),
    env: process.env,
    statePaths,
    demoMode,
    expectedTasks,
    runtimeTasks: () => cells.run.ready.get()?.tasks,
    activeDesktopIdentity,
    displayProductName,
    runtimeEnvironment,
    buildIdentity,
    nativeWorkspace,
    contextOwnerId: base.contextOwnerId,
    contextProviderProfileId: base.contextProviderProfileId,
    contextModel: base.contextModel,
    callerRelay: later.callerRelay,
    window: cells.view.window.get,
    chatGptHomeUrl: cells.chat.homeUrl.get,
    chatGptE2eOrigin: cells.chat.e2eOrigin.get,
    chatGptRoute: cells.chat.route.get,
    configuration: cells.desk.configuration.get,
    desktopAdmission: later.desktopAdmission,
    authorityTransitions: () => cells.authority.transitions,
    operationsStore: () => workspaces.operationsStore(),
    selectedTaskId: cells.surface.selectedTaskId.get,
    setSelectedTaskId: cells.surface.selectedTaskId.set,
    setSection: cells.surface.section.set,
    setShellOverlay: cells.surface.overlay.set,
    setSetupOpen: cells.surface.setupOpen.set,
    taskSurfaceFailures: () => cells.views.taskSurfaceFailures,
    applyLayout: later.applyLayout,
    publishLayout: later.publishLayout,
    focusForLayoutAfterRendererCommit: later.focusForLayoutAfterRendererCommit,
    publishTaskSurfaceStatus: later.publishTaskSurfaceStatus,
    chatGptWindowPresentationOption: later.chatGptWindowPresentationOption,
    liveChatGptSurfaceFactory: later.liveChatGptSurfaceFactory,
    chatGptTaskAdmissionReady: base.chatGptTaskAdmissionReady,
    tempPath: () => app.getPath("temp"),
    codexHostRuntimeRoot: later.codexHostRuntimeRoot,
    codexHostProcessHomePath: later.codexHostProcessHomePath,
    codexHostHomeOption: later.codexHostHomeOption,
    CodexNativeAgentHost: parts.CodexNativeAgentHost,
    PrivateAssignmentStore: parts.PrivateAssignmentStore,
    CancelAgentAssignment: parts.CancelAgentAssignment,
    AcknowledgeAgentResult: parts.AcknowledgeAgentResult,
    createExecutionFence: parts.createExecutionFence,
  });
  // The owner's workspace dialogs and commands and the operations log. Every
  // port that names a later declaration is a getter, read on first use.
  const workspaces = createShellWorkspace({
    configuration: cells.desk.configuration.get,
    configurationFailure: base.configurationFailure,
    authorityTransitions: () => cells.authority.transitions,
    desktopAdmission: later.desktopAdmission,
    codexAgentOperationActive: tasks.codexAgentOperationActive,
    secureMcpConnectorRuntime: () => cells.connector.runtime.get(),
    workspaceCheckEvidence,
    desktopGoCore: cells.desk.goCore.get,
    compiledGoCore: () => base.declarations.compiledGoCore,
    nativeWorkspace,
    window: cells.view.window.get,
    dialog,
    discoverExecutables,
    env: process.env,
    operationsDirectory: () => statePaths().operations,
  });

  return {
    nativeWorkspace,
    verificationWorkspaceAction,
    ...tasks,
    ...workspaces,
  };
}

export type TaskStep = ReturnType<typeof composeTasks>;
