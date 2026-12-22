import {
  ChatGptRoute,
  type ChatGptRouteOptions,
} from "../../../src/apps/desktop/chatgpt/route";
import { PrivateLiveTaskStore } from "./store";
import { TaskMutationGate } from "./gate";
import {
  ProductTaskCommandResultSchema,
  type ProductTaskCommandResult,
} from "../../../src/modules/chat/contract/product-task";
import { channels } from "../../../src/pkg/ipc/channels";
import type { ShellOverlay, SurfaceSection } from "../../../src/pkg/ipc/shell";
import { createPromotionFence } from "../host/fence";
import { admissionLease } from "../host/lease";
import type { agentCells, taskCells } from "../host/state";
import { observeOperation } from "../operations/observe";
import { createProductTasksState } from "../shell/demo";
import { tasksOf } from "./owner";
import { assembleTaskDispatch, type DispatchAssemblyPorts } from "./dispatch";
import { assembleProductAgent, type NativeAssemblyPorts } from "./native";
import type { ContextBinding } from "./context";
import { createLocalTaskOwner, type LocalTaskOwnerPorts } from "./local";
import { createTaskRoutes, type TaskRoutesPorts } from "./route";
import { createTaskSurface, type TaskSurfacePorts } from "./surface";
import { assembleTaskThread, type ThreadAssemblyPorts } from "./thread";

// The task state and its hosts: the task owner and the tasks' routes, the
// route, surface and command owners (each built once on first use), the native
// agent and the Codex thread side. Main lends its own owners, one it declares
// later as a function, and takes back what its other code calls.

type RoutePorts = TaskRoutesPorts<ChatGptRoute>;
type SurfacePorts = TaskSurfacePorts<ProductTaskCommandResult>;
type DemoPorts = Parameters<typeof createProductTasksState>[0];
export type TaskAssemblyPorts = Pick<
  NativeAssemblyPorts,
  | "authorityTransitions"
  | "buildIdentity"
  | "configuration"
  | "nativeWorkspace"
  | "tempPath"
  | "codexHostRuntimeRoot"
  | "codexHostProcessHomePath"
  | "codexHostHomeOption"
  | "CodexNativeAgentHost"
  | "PrivateAssignmentStore"
  | "CancelAgentAssignment"
  | "AcknowledgeAgentResult"
> &
  Pick<
    ThreadAssemblyPorts,
    | "contextOwnerId"
    | "contextProviderProfileId"
    | "contextModel"
    | "callerRelay"
    | "createExecutionFence"
  > &
  Readonly<{
    statePaths: () => ReturnType<NativeAssemblyPorts["statePaths"]> &
      ReturnType<ThreadAssemblyPorts["statePaths"]> &
      ReturnType<LocalTaskOwnerPorts["statePaths"]>;
    taskState: ReturnType<typeof taskCells>;
    agent: ReturnType<typeof agentCells>;
    userData: () => string;
    env: Readonly<Record<string, string | undefined>>;
    demoMode: boolean;
    expectedTasks: DemoPorts["expectedTasks"];
    runtimeTasks: DemoPorts["runtimeTasks"];
    activeDesktopIdentity: RoutePorts["activeDesktopIdentity"];
    displayProductName: string;
    runtimeEnvironment: string;
    window: () => ReturnType<RoutePorts["window"]> &
      ReturnType<SurfacePorts["currentWindow"]>;
    chatGptHomeUrl: () => string;
    chatGptE2eOrigin: () => string | null;
    chatGptRoute: () => unknown;
    desktopAdmission: () => ReturnType<
      DispatchAssemblyPorts["desktopAdmission"]
    >;
    selectedTaskId: () => string;
    setSelectedTaskId: (value: string) => void;
    setSection: (value: SurfaceSection) => void;
    setShellOverlay: (value: ShellOverlay) => void;
    setSetupOpen: (value: boolean) => void;
    taskSurfaceFailures: () => Map<string, string>;
    applyLayout: () => void;
    publishLayout: () => void;
    focusForLayoutAfterRendererCommit: () => void;
    publishTaskSurfaceStatus: SurfacePorts["publishTaskSurfaceStatus"];
    chatGptWindowPresentationOption: RoutePorts["chatGptWindowPresentationOption"];
    liveChatGptSurfaceFactory: RoutePorts["liveChatGptSurfaceFactory"];
    chatGptTaskAdmissionReady: () => boolean;
    operationsStore: () => Parameters<typeof observeOperation>[0];
  }>;

export function assembleTasks(ports: TaskAssemblyPorts) {
  const {
    taskState,
    agent,
    env,
    demoMode,
    buildIdentity,
    window,
    chatGptHomeUrl,
    statePaths,
  } = ports;

  // S35-03/2: takes the SAME cross-process lease a promotion holds from
  // before its drain check through placement, for the whole durable admission
  // — not merely a synchronous check of it (see `host/fence.ts`). An unsafe or
  // unreadable lease state refuses admission rather than surfacing the lease
  // error as an unrelated crash; `verify` fences the durable write against a
  // lease file replaced by hand. The ChatGPT journals write under the same one.
  const promotionFence = createPromotionFence(
    admissionLease(ports.userData, buildIdentity.buildId),
  );
  const liveTaskRoutes = new Map<string, ChatGptRoute>();
  const managedChatGptRoutes = new Set<ChatGptRoute>();
  const taskMutations = new TaskMutationGate();
  // Every change of a task goes through this one owner.
  const taskOwner = createLocalTaskOwner({
    promotion: promotionFence,
    liveTaskStore: taskState.store.get,
    setLiveTaskStore: taskState.store.set,
    liveTaskPersistence: taskState.persistence.get,
    setLiveTaskPersistence: taskState.persistence.set,
    liveTaskRegistryRestored: taskState.registryRestored.get,
    setLiveTaskRegistryRestored: taskState.registryRestored.set,
    setSelectedTaskId: ports.setSelectedTaskId,
    chatGptHomeUrl,
    liveTaskRoutes,
    statePaths,
    createLiveChatGptRoute,
    openStore: (root, hooks) => new PrivateLiveTaskStore({ root }, hooks),
    publishTasksState,
    agentStartRolledBack: async (taskId) => {
      await agent.store
        .get()!
        .remove(taskId)
        .catch(() => undefined);
    },
    env,
  });

  function taskRoutes() {
    return (taskRoutesCache ??= createTaskRoutes({
      window,
      chatGptHomeUrl,
      chatGptE2eOrigin: ports.chatGptE2eOrigin,
      managedChatGptRoutes,
      owner: taskOwner,
      activeDesktopIdentity: ports.activeDesktopIdentity,
      channels,
      displayProductName: ports.displayProductName,
      runtimeEnvironment: ports.runtimeEnvironment,
      chatGptWindowPresentationOption: ports.chatGptWindowPresentationOption,
      liveChatGptSurfaceFactory: ports.liveChatGptSurfaceFactory,
      openRoute: (options) => new ChatGptRoute(options),
      writeStderr: (text) => {
        process.stderr.write(text);
      },
      env,
    }));
  }
  let taskRoutesCache: ReturnType<
    typeof createTaskRoutes<ChatGptRoute>
  > | null = null;

  function taskSurface() {
    return (taskSurfaceCache ??= createTaskSurface<ProductTaskCommandResult>({
      currentWindow: window,
      demoMode,
      channels,
      desktopAdmission: ports.desktopAdmission(),
      owner: taskOwner,
      liveTaskRoutes,
      taskSurfaceFailures: ports.taskSurfaceFailures(),
      parseResult: (candidate) =>
        ProductTaskCommandResultSchema.parse(candidate),
      publishTaskSurfaceStatus: ports.publishTaskSurfaceStatus,
      applyLayout: ports.applyLayout,
      focusForLayoutAfterRendererCommit:
        ports.focusForLayoutAfterRendererCommit,
    }));
  }
  let taskSurfaceCache: ReturnType<
    typeof createTaskSurface<ProductTaskCommandResult>
  > | null = null;

  function productTasksState() {
    return (productTasksCache ??= createProductTasksState({
      runtimeTasks: ports.runtimeTasks,
      expectedTasks: ports.expectedTasks,
      demoMode,
      liveSnapshot: () => tasksOf(taskOwner),
    })).productTasksState();
  }
  let productTasksCache: ReturnType<typeof createProductTasksState> | null =
    null;

  // The owner shows what it could not read as unavailable tasks, so its answer
  // asks nothing more of the start.
  async function initializeLiveTaskState(): Promise<void> {
    await taskOwner.open();
  }

  // Quit: no Route B turn is admitted from here on, and the saves close behind
  // the ends of those admitted before.
  function stopTaskAdmission(): void {
    void thread.routeBTurns.close();
  }

  function closeLiveTaskSaves(deadlineAt: number): Promise<void> {
    return taskOwner.seal(deadlineAt, thread.routeBTurns.close());
  }

  function createManagedChatGptRoute(
    options: ChatGptRouteOptions,
  ): ChatGptRoute {
    return taskRoutes().managed(options);
  }

  function createLiveChatGptRoute(
    taskId: string,
    label: string,
    initialUrl?: string,
  ): ChatGptRoute {
    return taskRoutes().live(taskId, label, initialUrl);
  }

  function createContextSummaryFallbackRoute(
    binding: ContextBinding,
    recoveredConversationUrl?: string,
  ): ChatGptRoute {
    return taskRoutes().contextSummaryFallback(
      binding,
      recoveredConversationUrl,
    );
  }

  function publishTasksState(): void {
    taskSurface().publishTasksState();
  }

  function taskFailure(
    error: Extract<ProductTaskCommandResult, { ok: false }>["error"],
  ): ProductTaskCommandResult {
    return taskSurface().taskFailure(error);
  }

  function taskSuccess(taskId: string | null): ProductTaskCommandResult {
    return taskSurface().taskSuccess(taskId);
  }

  async function openLiveTaskSurface(taskId: string): Promise<boolean> {
    return taskSurface().openLiveTaskSurface(taskId);
  }

  const native = assembleProductAgent({
    agent,
    owner: taskOwner,
    taskMutations,
    authorityTransitions: ports.authorityTransitions,
    taskFailure,
    taskSuccess,
    publishTasksState,
    buildIdentity,
    configuration: ports.configuration,
    statePaths,
    nativeWorkspace: ports.nativeWorkspace,
    tempPath: ports.tempPath,
    codexHostRuntimeRoot: ports.codexHostRuntimeRoot,
    codexHostProcessHomePath: ports.codexHostProcessHomePath,
    codexHostHomeOption: ports.codexHostHomeOption,
    CodexNativeAgentHost: ports.CodexNativeAgentHost,
    PrivateAssignmentStore: ports.PrivateAssignmentStore,
    CancelAgentAssignment: ports.CancelAgentAssignment,
    AcknowledgeAgentResult: ports.AcknowledgeAgentResult,
  });

  const thread = assembleTaskThread({
    statePaths,
    contextOwnerId: ports.contextOwnerId,
    contextProviderProfileId: ports.contextProviderProfileId,
    contextModel: ports.contextModel,
    taskMutations,
    owner: taskOwner,
    tasksLoaded: taskOwner.loaded,
    liveTaskRoutes,
    agent,
    admissionReady: ports.chatGptTaskAdmissionReady,
    callerRelay: ports.callerRelay,
    createExecutionFence: ports.createExecutionFence,
    publishTasksState,
    openLiveTaskSurface,
    createLiveChatGptRoute,
    createContextSummaryFallbackRoute,
  });

  const { runProductTaskCommand } = assembleTaskDispatch({
    taskFailure,
    taskSuccess,
    desktopAdmission: ports.desktopAdmission,
    demoMode,
    taskMutations,
    owner: taskOwner,
    writable: taskOwner.writable,
    liveTaskRoutes,
    selectedTaskId: ports.selectedTaskId,
    setSelectedTaskId: ports.setSelectedTaskId,
    setSection: ports.setSection,
    setShellOverlay: ports.setShellOverlay,
    setSetupOpen: ports.setSetupOpen,
    agent,
    configuration: ports.configuration,
    chatGptRoute: ports.chatGptRoute,
    routeBTaskLifecycle: thread.routeBTaskLifecycle,
    buildIdentity,
    applyLayout: ports.applyLayout,
    publishLayout: ports.publishLayout,
    publishTasksState,
    openLiveTaskSurface,
    chatGptTaskAdmissionReady: ports.chatGptTaskAdmissionReady,
    createLiveChatGptRoute,
    native,
    operationsStore: ports.operationsStore,
  });

  return {
    promotionFence,
    taskOwner,
    liveTaskRoutes,
    managedChatGptRoutes,
    taskMutations,
    ...native,
    contextHost: thread.contextHost,
    contextBinding: thread.contextHost.binding,
    productTasksState,
    initializeLiveTaskState,
    stopTaskAdmission,
    closeLiveTaskSaves,
    createManagedChatGptRoute,
    taskFailure,
    openLiveTaskSurface,
    runProductTaskCommand,
  };
}
