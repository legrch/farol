// A scripted stand-in for the Go engine behind one connector socket, for the
// coding task tools: no Codex, journal or authority. It keeps what the handoff
// promises a caller, one create per operation ID, and nothing else. The real
// engine replaces it once the service is wired.
import { createHash } from "node:crypto";
import {
  validate,
  type ComputerConnectorBinding,
} from "../../apps/desktop/engine/bridge/wire.ts";
import { serveConnector, type Fields } from "./connector-engine.ts";

export const handoffRevision = "0123456789abcdef0123456789abcdef01234567";

const requestShapes: Readonly<Record<string, string>> = {
  "task.handoff.catalogue": "Empty",
  "task.handoff.list": "TaskHandoffListRequest",
  "task.handoff.status": "TaskHandoffStatusRequest",
  "task.handoff.result": "TaskHandoffResultRequest",
  "task.handoff.operation": "TaskHandoffOperationRequest",
  "task.handoff.create": "TaskHandoffCreate",
  "task.handoff.message": "TaskHandoffFollow",
  "task.handoff.continue": "TaskHandoffFollow",
  "task.handoff.stop": "TaskHandoffStop",
};
const effects = ["create", "message", "continue", "stop"].map(
  (name) => "task.handoff." + name,
);

type Task = {
  taskId: string;
  dispatchId: string;
  reads: number;
  stopped: boolean;
  messages: string[];
};
type Receipt = {
  state: "known";
  code: "";
  reference: { threadId: string; turnId: string };
  lifecycle: "running";
  result: "";
  cancelRequested: boolean;
};
export type HandoffEngine = Readonly<{
  /** Every handoff request that arrived, in order. */
  requests: readonly Readonly<{
    method: string;
    operationId: string | undefined;
    body: Fields;
  }>[];
  /** Operations log rows the adapter sent. */
  rows: readonly unknown[];
  /** How many connections were admitted. */
  connections(): number;
  /** How many tasks were started. */
  creates(): number;
  messages(): readonly string[];
  close(): Promise<void>;
}>;

export async function startHandoffEngine(
  socketPath: string,
  binding: ComputerConnectorBinding,
  token: string,
  // Cuts the connection once, after the first request of that method is stored
  // and before it is answered.
  // With `unavailable` the service answers that it offers nothing now, and
  // switched off it serves no handoff method.
  options: Readonly<{
    cutAfter?: "create" | "message" | "stop";
    unavailable?: boolean;
    off?: boolean;
  }> = {},
): Promise<HandoffEngine> {
  const requests: HandoffEngine["requests"][number][] = [];
  const operations = new Map<string, Fields>();
  const tasks = new Map<string, Task>();
  let created = 0;
  let cut = options.cutAfter && "task.handoff." + options.cutAfter;

  const receipt = (cancelRequested = false): Receipt => ({
    state: "known",
    code: "",
    reference: { threadId: "thread-1", turnId: "turn-1" },
    lifecycle: "running",
    result: "",
    cancelRequested,
  });
  // The first read after the start does not know the outcome yet.
  const lifecycle = (task: Task) =>
    task.stopped
      ? "interrupted"
      : task.reads < 2
        ? "outcome_unknown"
        : "running";
  const row = (task: Task) => ({
    taskId: task.taskId,
    dispatchId: task.dispatchId,
    lifecycle: lifecycle(task),
    ...(lifecycle(task) === "outcome_unknown" ? { pending: "create" } : {}),
    cancelRequested: task.stopped,
    revision: String(task.reads + 1),
  });
  const running = () => [...tasks.values()].some((task) => !task.stopped);

  function answer(
    method: string,
    body: Fields,
    operationId: string | undefined,
  ): { data: Fields } | { code: string } {
    const task = tasks.get(body.taskId as string);
    switch (method) {
      case "task.handoff.catalogue":
        return {
          data: {
            projects: [
              {
                projectId: "project",
                workspaceId: "workspace",
                folder: "/work/project",
                revision: handoffRevision,
                provider: "codex",
                model: "scripted",
                sandbox: "workspace-write",
                approvalPolicy: "on-request",
                expiresAt: "2099-01-01T00:00:00Z",
                see: true,
                control: true,
                capabilities: capabilities(!running(), false),
              },
            ],
          },
        };
      case "task.handoff.list":
        return { data: { rows: [...tasks.values()].map(row) } };
      case "task.handoff.operation": {
        const stored = operations.get(body.operationId as string);
        return stored ? { data: stored } : { code: "TASK_NOT_FOUND" };
      }
      case "task.handoff.create": {
        const stored = operations.get(operationId!);
        if (stored)
          return {
            data: {
              taskId: stored.taskId,
              dispatchId: operationId,
              accepted: true,
              receipt: stored.receipt,
            },
          };
        if (body.expectedRevision !== handoffRevision)
          return { code: "TASK_REVISION_CHANGED" };
        if (running()) return { code: "TASK_CAPACITY_REACHED" };
        created++;
        const taskId =
          "t-" +
          createHash("sha256").update(operationId!).digest("hex").slice(0, 24);
        tasks.set(taskId, {
          taskId,
          dispatchId: operationId!,
          reads: 0,
          stopped: false,
          messages: [],
        });
        return store("create", operationId!, taskId, {
          dispatchId: operationId,
        });
      }
    }
    if (!task) return { code: "TASK_NOT_FOUND" };
    if (method === "task.handoff.status") {
      task.reads++;
      return {
        data: {
          row: row(task),
          reference: receipt().reference,
          capabilities: capabilities(false, lifecycle(task) === "running"),
          mayNeedApproval: !task.stopped,
          observed: true,
        },
      };
    }
    if (body.dispatchId !== task.dispatchId) return { code: "TASK_TURN_STALE" };
    switch (method) {
      case "task.handoff.result":
        return {
          data: {
            taskId: task.taskId,
            dispatchId: task.dispatchId,
            lifecycle: lifecycle(task),
            retained: true,
            observed: true,
            text: `stopped after ${task.messages.length} correction(s)`,
          },
        };
      case "task.handoff.message":
        if (lifecycle(task) !== "running") return { code: "TASK_NOT_RUNNING" };
        task.messages.push(body.message as string);
        return store("message", operationId!, task.taskId, {});
      case "task.handoff.stop": {
        task.stopped = true;
        const stopped = receipt(true);
        operations.set(operationId!, {
          operationId,
          action: "cancel",
          taskId: task.taskId,
          accepted: true,
          receipt: stopped,
        });
        return {
          data: {
            taskId: task.taskId,
            receipt: stopped,
            requested: true,
            ended: false,
          },
        };
      }
      default:
        return { code: "TASK_CAPABILITY_UNAVAILABLE" };
    }
  }
  function capabilities(create: boolean, control: boolean) {
    return {
      create,
      continue: false,
      resume: false,
      message: control,
      cancel: control,
    };
  }
  function store(
    action: "create" | "message",
    operationId: string,
    taskId: string,
    also: Fields,
  ): { data: Fields } {
    const kept = receipt();
    operations.set(operationId, {
      operationId,
      action,
      taskId,
      accepted: true,
      receipt: kept,
    });
    return { data: { taskId, ...also, accepted: true, receipt: kept } };
  }

  const server = await serveConnector(
    socketPath,
    binding,
    token,
    options.off ? [] : Object.keys(requestShapes),
    (method, body, operationId) => {
      const shape = requestShapes[method];
      if (
        !shape ||
        !validate(shape, body) ||
        effects.includes(method) !== (operationId !== undefined)
      )
        return { code: "TASK_INPUT_INVALID" };
      requests.push({ method, operationId, body });
      if (options.unavailable)
        return { status: "unavailable", code: "TASK_CAPABILITY_UNAVAILABLE" };
      const out = answer(method, body, operationId);
      if (method === cut) {
        cut = undefined;
        return "cut";
      }
      return out;
    },
  );
  return {
    requests,
    rows: server.rows,
    connections: server.connections,
    creates: () => created,
    messages: () => [...tasks.values()].flatMap((task) => task.messages),
    close: server.close,
  };
}
