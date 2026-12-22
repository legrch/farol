import { randomUUID } from "node:crypto";
import { launchCodexAppServer } from "../../../src/apps/desktop/codex-app-server-process";
import { CodexAgentWorkspaceProbe } from "../../../src/apps/desktop/codex-agent-workspace-probe";
import { probeCodexHost } from "../../../src/apps/desktop/codex-host-probe";
import {
  FAROL_BACKED_PRODUCT_AGENT_ENABLED,
  farolBackedProductAgentRoute,
} from "../../../src/apps/desktop/foundation-feature-gates";
import type { LiveTaskRegistry } from "../../../src/apps/desktop/live-task-registry";
import { runProductAgentAssignment } from "../../../src/apps/desktop/product-agent-assignment";
import type { ProductAgentContext } from "../../../src/apps/desktop/product-agent-context";
import type { ProductAgentInput } from "../../../src/apps/desktop/product-agent-store";
import type { TaskMutationGate } from "../../../src/apps/desktop/task-mutation-gate";
import type {
  ProductTask,
  ProductTaskAgent,
  ProductTaskCommandResult,
} from "../../../src/modules/chat/contract/product-task";
import type { agentCells } from "../host/state";
import { createProductAgentHost } from "./agent";
import type { ProductAgentHostPorts } from "./ports";

// Binds the native Product Agent host of task/agent.ts to its concrete process
// helpers, built once on first use, and answers whether a Codex agent operation
// holds the desktop. Main lends its owners and the agent module's classes; one
// it declares later is a function, read when the host is built.

type HostPorts = ProductAgentHostPorts<ProductTaskCommandResult>;

export type NativeAssemblyPorts = Pick<
  HostPorts,
  | "taskFailure"
  | "taskSuccess"
  | "persistLiveTaskState"
  | "publishTasksState"
  | "buildIdentity"
  | "configuration"
  | "statePaths"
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
  Readonly<{
    agent: ReturnType<typeof agentCells>;
    liveTaskRegistry: LiveTaskRegistry;
    taskMutations: TaskMutationGate;
    authorityTransitions: () => HostPorts["authorityTransitions"];
  }>;

export function assembleProductAgent(ports: NativeAssemblyPorts) {
  const { agent, liveTaskRegistry } = ports;

  function productAgentHost() {
    return (productAgentHostCache ??=
      createProductAgentHost<ProductTaskCommandResult>({
        taskFailure: ports.taskFailure,
        taskSuccess: ports.taskSuccess,
        productAgentEnabled: FAROL_BACKED_PRODUCT_AGENT_ENABLED,
        farolBackedProductAgentRoute: () => farolBackedProductAgentRoute(),
        buildIdentity: ports.buildIdentity,
        configuration: ports.configuration,
        productAgentStore: agent.store.get,
        liveTaskRegistry,
        taskMutations: ports.taskMutations,
        authorityTransitions: ports.authorityTransitions(),
        activeProductAgentSession: agent.session.get,
        setActiveProductAgentSession: agent.session.set,
        persistedProductAgentExpiry: agent.expiry.get,
        setPersistedProductAgentExpiry: agent.expiry.set,
        persistLiveTaskState: ports.persistLiveTaskState,
        publishTasksState: ports.publishTasksState,
        statePaths: ports.statePaths,
        nativeWorkspace: ports.nativeWorkspace,
        tempPath: ports.tempPath,
        codexHostRuntimeRoot: ports.codexHostRuntimeRoot,
        codexHostProcessHomePath: ports.codexHostProcessHomePath,
        codexHostHomeOption: ports.codexHostHomeOption,
        probeCodexHost,
        launchCodexAppServer,
        runProductAgentAssignment,
        CodexNativeAgentHost: ports.CodexNativeAgentHost,
        CodexAgentWorkspaceProbe,
        PrivateAssignmentStore: ports.PrivateAssignmentStore,
        CancelAgentAssignment: ports.CancelAgentAssignment,
        AcknowledgeAgentResult: ports.AcknowledgeAgentResult,
        randomUUID,
        clock: () => Date.now(),
        setTimer: (callback, delayMs) => setTimeout(callback, delayMs),
        clearTimer: (timer) => {
          clearTimeout(timer);
        },
      }));
  }
  let productAgentHostCache: ReturnType<
    typeof createProductAgentHost<ProductTaskCommandResult>
  > | null = null;

  function pendingProductAgentTaskId(): string | null {
    return (
      liveTaskRegistry
        .snapshot()
        .tasks.find(
          (task) =>
            task.agent?.phase === "running" ||
            (task.agent?.phase === "completed" &&
              task.agent.parentDelivery !== "acknowledged"),
        )?.taskId ?? null
    );
  }

  return {
    pendingProductAgentTaskId,
    codexAgentOperationActive(): boolean {
      return (
        agent.check.get() !== null ||
        agent.session.get() !== null ||
        pendingProductAgentTaskId() !== null
      );
    },
    productAgentCapabilityAvailable(): boolean {
      return productAgentHost().productAgentCapabilityAvailable();
    },
    persistProductAgentSummary(
      taskId: string,
      summary: ProductTaskAgent,
    ): Promise<boolean> {
      return productAgentHost().persistProductAgentSummary(taskId, summary);
    },
    productAgentUnknownSummaryFromTask(
      value: ProductTaskAgent,
    ): ProductTaskAgent {
      return productAgentHost().productAgentUnknownSummaryFromTask(value);
    },
    productAgentAssignmentBinding(input: ProductAgentInput): string {
      return productAgentHost().productAgentAssignmentBinding(input);
    },
    productAgentAssignmentMatches(
      value: ProductTaskAgent,
      input: ProductAgentInput,
    ): boolean {
      return productAgentHost().productAgentAssignmentMatches(value, input);
    },
    recoverProductAgentExpiry(): Promise<void> {
      return productAgentHost().recoverProductAgentExpiry();
    },
    cancelProductAgentTask(
      task: ProductTask,
    ): Promise<ProductTaskCommandResult> {
      return productAgentHost().cancelProductAgentTask(task);
    },
    executeProductAgent(
      task: ProductTask,
      input: ProductAgentInput,
      context: ProductAgentContext,
      admission: "new" | "rejoin",
    ): Promise<ProductTaskCommandResult> {
      return productAgentHost().executeProductAgent(
        task,
        input,
        context,
        admission,
      );
    },
  };
}
