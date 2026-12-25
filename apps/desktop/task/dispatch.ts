import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import {
  ProductTaskCommandSchema,
  type ProductTaskCommandResult,
} from "../../../src/modules/chat/contract/product-task";
import { observeOperation } from "../operations/observe";
import { createTaskCommands } from "./command";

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
    recordAgentUnknown: CommandPorts["recordAgentUnknown"];
    operationsStore: () => Parameters<typeof observeOperation>[0];
  }>;

export function assembleTaskDispatch(ports: DispatchAssemblyPorts) {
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
      chatGptRoute: ports.chatGptRoute,
      routeBTaskLifecycle: ports.routeBTaskLifecycle,
      routeTurns: ports.routeTurns,
      applyLayout: ports.applyLayout,
      publishLayout: ports.publishLayout,
      publishTasksState: ports.publishTasksState,
      openLiveTaskSurface: ports.openLiveTaskSurface,
      chatGptTaskAdmissionReady: ports.chatGptTaskAdmissionReady,
      createLiveChatGptRoute: ports.createLiveChatGptRoute,
      recordAgentUnknown: ports.recordAgentUnknown,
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
