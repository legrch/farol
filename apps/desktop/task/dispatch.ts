import { randomUUID } from "node:crypto";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import { FAROL_BACKED_PRODUCT_AGENT_ENABLED } from "../host/features";
import {
  ProductTaskCommandSchema,
  type ProductTaskCommandResult,
} from "../../../src/modules/chat/contract/product-task";
import type { agentCells } from "../host/state";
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
  | "owner"
  | "writable"
  | "selectedTaskId"
  | "setSelectedTaskId"
  | "setSection"
  | "setShellOverlay"
  | "setSetupOpen"
  | "configuration"
  | "chatGptRoute"
  | "routeBTaskLifecycle"
  | "routeTurns"
  | "applyLayout"
  | "publishLayout"
  | "publishTasksState"
  | "openLiveTaskSurface"
  | "chatGptTaskAdmissionReady"
  | "createLiveChatGptRoute"
> &
  Readonly<{
    desktopAdmission: () => CommandPorts["desktopAdmission"];
    liveTaskRoutes: Map<
      string,
      Pick<
        ChatGptRoute,
        "setTitle" | "cancelActiveTask" | "holdSend" | "pageTurnEpoch"
      >
    >;
    agent: ReturnType<typeof agentCells>;
    buildIdentity: Readonly<{ buildId: string }>;
    native: ReturnType<typeof assembleProductAgent>;
    operationsStore: () => Parameters<typeof observeOperation>[0];
  }>;

export function assembleTaskDispatch(ports: DispatchAssemblyPorts) {
  const { agent, native } = ports;

  function taskCommands() {
    return (taskCommandsCache ??= createTaskCommands<ProductTaskCommandResult>({
      parseCommand: (value) => ProductTaskCommandSchema.safeParse(value),
      taskFailure: ports.taskFailure,
      taskSuccess: ports.taskSuccess,
      desktopAdmission: ports.desktopAdmission(),
      demoMode: ports.demoMode,
      taskMutations: ports.taskMutations,
      owner: ports.owner,
      writable: ports.writable,
      turnEpoch: (taskId) =>
        ports.liveTaskRoutes.get(taskId)?.pageTurnEpoch() ?? null,
      liveTaskRoutes: ports.liveTaskRoutes,
      selectedTaskId: ports.selectedTaskId,
      setSelectedTaskId: ports.setSelectedTaskId,
      setSection: ports.setSection,
      setShellOverlay: ports.setShellOverlay,
      setSetupOpen: ports.setSetupOpen,
      productAgentEnabled: FAROL_BACKED_PRODUCT_AGENT_ENABLED,
      activeProductAgentSession: agent.session.get,
      persistedProductAgentExpiry: agent.expiry.get,
      setPersistedProductAgentExpiry: agent.expiry.set,
      configuration: ports.configuration,
      productAgentStore: agent.store.get,
      chatGptRoute: ports.chatGptRoute,
      routeBTaskLifecycle: ports.routeBTaskLifecycle,
      routeTurns: ports.routeTurns,
      buildId: ports.buildIdentity.buildId,
      randomUUID,
      now: () => Date.now(),
      applyLayout: ports.applyLayout,
      publishLayout: ports.publishLayout,
      publishTasksState: ports.publishTasksState,
      openLiveTaskSurface: ports.openLiveTaskSurface,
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
