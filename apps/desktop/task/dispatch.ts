import { randomUUID } from "node:crypto";
import { FAROL_BACKED_PRODUCT_AGENT_ENABLED } from "../../../src/apps/desktop/foundation-feature-gates";
import {
  ProductTaskCommandSchema,
  type ProductTaskCommandResult,
} from "../../../src/modules/chat/contract/product-task";
import type { agentCells, taskCells } from "../host/state";
import { observeOperation } from "../operations/observe";
import { createTaskCommands } from "./command";
import type { assembleProductAgent } from "./native";

// The `task.*` entry: the command owner of task/command.ts, built once on first
// use, behind the operation record of a command that parses. The surrounding
// assembly lends its owners and helpers.

type CommandPorts = Parameters<
  typeof createTaskCommands<ProductTaskCommandResult>
>[0];

export type DispatchAssemblyPorts = Pick<
  CommandPorts,
  | "taskFailure"
  | "taskSuccess"
  | "demoMode"
  | "taskMutations"
  | "liveTaskRegistry"
  | "liveTaskRoutes"
  | "liveTaskConversationUrls"
  | "selectedTaskId"
  | "setSelectedTaskId"
  | "setSection"
  | "setShellOverlay"
  | "setSetupOpen"
  | "configuration"
  | "chatGptRoute"
  | "routeBTaskLifecycle"
  | "turnLifecycle"
  | "applyLayout"
  | "publishLayout"
  | "publishTasksState"
  | "openLiveTaskSurface"
  | "persistLiveTaskState"
  | "surfaceLiveTaskPersistenceFailure"
  | "chatGptTaskAdmissionReady"
  | "createLiveChatGptRoute"
> &
  Readonly<{
    desktopAdmission: () => CommandPorts["desktopAdmission"];
    taskState: ReturnType<typeof taskCells>;
    agent: ReturnType<typeof agentCells>;
    buildIdentity: Readonly<{ buildId: string }>;
    native: ReturnType<typeof assembleProductAgent>;
    operationsStore: () => Parameters<typeof observeOperation>[0];
  }>;

export function assembleTaskDispatch(ports: DispatchAssemblyPorts) {
  const { taskState, agent, native } = ports;

  function taskCommands() {
    return (taskCommandsCache ??= createTaskCommands<ProductTaskCommandResult>({
      parseCommand: (value) => ProductTaskCommandSchema.safeParse(value),
      taskFailure: ports.taskFailure,
      taskSuccess: ports.taskSuccess,
      desktopAdmission: ports.desktopAdmission(),
      demoMode: ports.demoMode,
      taskMutations: ports.taskMutations,
      liveTaskRegistry: ports.liveTaskRegistry,
      liveTaskRoutes: ports.liveTaskRoutes,
      liveTaskConversationUrls: ports.liveTaskConversationUrls,
      selectedTaskId: ports.selectedTaskId,
      setSelectedTaskId: ports.setSelectedTaskId,
      setSection: ports.setSection,
      setShellOverlay: ports.setShellOverlay,
      setSetupOpen: ports.setSetupOpen,
      liveTaskStore: taskState.store.get,
      setLiveTaskStore: taskState.store.set,
      productAgentEnabled: FAROL_BACKED_PRODUCT_AGENT_ENABLED,
      activeProductAgentSession: agent.session.get,
      persistedProductAgentExpiry: agent.expiry.get,
      setPersistedProductAgentExpiry: agent.expiry.set,
      configuration: ports.configuration,
      productAgentStore: agent.store.get,
      chatGptRoute: ports.chatGptRoute,
      routeBTaskLifecycle: ports.routeBTaskLifecycle,
      turnLifecycle: ports.turnLifecycle,
      buildId: ports.buildIdentity.buildId,
      randomUUID,
      now: () => Date.now(),
      applyLayout: ports.applyLayout,
      publishLayout: ports.publishLayout,
      publishTasksState: ports.publishTasksState,
      openLiveTaskSurface: ports.openLiveTaskSurface,
      persistLiveTaskState: ports.persistLiveTaskState,
      surfaceLiveTaskPersistenceFailure:
        ports.surfaceLiveTaskPersistenceFailure,
      chatGptTaskAdmissionReady: ports.chatGptTaskAdmissionReady,
      createLiveChatGptRoute: ports.createLiveChatGptRoute,
      pendingProductAgentTaskId: native.pendingProductAgentTaskId,
      productAgentAssignmentBinding: native.productAgentAssignmentBinding,
      productAgentAssignmentMatches: native.productAgentAssignmentMatches,
      productAgentUnknownSummaryFromTask:
        native.productAgentUnknownSummaryFromTask,
      persistProductAgentSummary: native.persistProductAgentSummary,
      executeProductAgent: native.executeProductAgent,
      cancelProductAgentTask: native.cancelProductAgentTask,
    }));
  }
  let taskCommandsCache: ReturnType<
    typeof createTaskCommands<ProductTaskCommandResult>
  > | null = null;

  function runProductTaskCommand(
    value: unknown,
  ): Promise<ProductTaskCommandResult> {
    const parsed = ProductTaskCommandSchema.safeParse(value);
    if (!parsed.success) return runProductTaskCommandObserved(value);
    return observeOperation(
      ports.operationsStore(),
      { source: "Codex", kind: `task.${parsed.data.kind}`, target: {} },
      () => runProductTaskCommandObserved(value),
    );
  }
  function runProductTaskCommandObserved(
    value: unknown,
  ): Promise<ProductTaskCommandResult> {
    return taskCommands().run(value);
  }

  return { runProductTaskCommand };
}
