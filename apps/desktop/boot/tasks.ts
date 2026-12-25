import { dialog } from "electron";
import { discoverExecutables } from "../host/discovery";
import type { DesktopAdmission } from "../host/admission";
import { createShellWorkspace } from "../shell/workspace";
import { assembleTasks, type TaskAssemblyPorts } from "../task/assembly";
import type { AuthorityStep } from "./authority";
import type { DesktopBase } from "./base";

// The task state and its hosts, and the owner's workspace commands. Everything
// named in `later` is built after this step and read only when a call runs.

export type TaskStepPorts = Pick<
  TaskAssemblyPorts,
  | "callerRelay"
  | "applyLayout"
  | "publishLayout"
  | "focusForLayoutAfterRendererCommit"
  | "publishTaskSurfaceStatus"
  | "chatGptWindowPresentationOption"
  | "liveChatGptSurfaceFactory"
> &
  Readonly<{
    desktopAdmission: () => DesktopAdmission;
  }>;

export function composeTasks(
  base: DesktopBase,
  done: AuthorityStep,
  later: TaskStepPorts,
) {
  const { cells } = base;
  const {
    runtimeEnvironment,
    activeDesktopIdentity,
    displayProductName,
    demoMode,
    expectedTasks,
  } = base.environment;
  // The task state and its hosts; see apps/desktop/task/assembly.ts.
  const tasks = assembleTasks({
    desktopGoCore: cells.desk.goCore.get,
    env: process.env,
    demoMode,
    expectedTasks,
    activeDesktopIdentity,
    displayProductName,
    runtimeEnvironment,
    contextOwnerId: base.contextOwnerId,
    contextProviderProfileId: base.contextProviderProfileId,
    contextModel: base.contextModel,
    callerRelay: later.callerRelay,
    agentInputs: () => base.environment.statePaths().productAgentInputs,
    window: cells.view.window.get,
    chatGptHomeUrl: cells.chat.homeUrl.get,
    chatGptE2eOrigin: cells.chat.e2eOrigin.get,
    chatGptRoute: cells.chat.route.get,
    desktopAdmission: later.desktopAdmission,
    agentChanged: () => void done.desktopFacts.changed(),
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
  });
  // The owner's workspace dialogs and commands and the operations log. Every
  // port that names a later declaration is a getter, read on first use.
  const workspaces = createShellWorkspace({
    configurationFailure: base.configurationFailure,
    facts: () => done.desktopFacts,
    desktopGoCore: cells.desk.goCore.get,
    window: cells.view.window.get,
    dialog,
    discoverExecutables,
    env: process.env,
  });

  return {
    ...tasks,
    ...workspaces,
  };
}

export type TaskStep = ReturnType<typeof composeTasks>;
