// A scripted stand-in for the Go engine behind one connector socket, for the
// coding task tools: real framing, no Codex, journal or authority. It keeps what
// the handoff promises a caller, one create per operation ID, and nothing else.
// The real engine replaces it once the service is wired.
import { createHash } from "node:crypto";
import net from "node:net";
import { isDeepStrictEqual } from "node:util";
import { Decoder, frame } from "../../apps/desktop/bridge/frame.ts";
import {
  maxFrameBytes,
  protocolMajor,
  protocolMinor,
  validate,
  type ComputerConnectorBinding,
  type Request,
} from "../../apps/desktop/bridge/wire.ts";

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

type Fields = Record<string, unknown>;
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
  // Cuts the connection once, after the first create is stored and before it
  // is answered.
  options: Readonly<{ cutAfterCreate?: boolean }> = {},
): Promise<HandoffEngine> {
  const requests: HandoffEngine["requests"][number][] = [];
  const rows: unknown[] = [];
  const operations = new Map<string, Fields>();
  const tasks = new Map<string, Task>();
  const sockets = new Set<net.Socket>();
  let admitted = 0;
  let created = 0;
  let cut = options.cutAfterCreate === true;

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

  function serve(socket: net.Socket): void {
    const context = {
      profileId: binding.profileId,
      backendGeneration: binding.backendGeneration,
    };
    const decoder = new Decoder();
    const waits = new Set<NodeJS.Timeout>();
    let bound = false;
    const send = (value: unknown) => {
      if (!socket.destroyed) socket.write(frame(value));
    };
    const receive = (value: unknown): void => {
      if (!bound) {
        if (!isDeepStrictEqual(value, { binding, token })) {
          socket.destroy();
          return;
        }
        bound = true;
        admitted++;
        send(binding);
        return;
      }
      if (!validate("Request", value)) {
        socket.destroy();
        return;
      }
      const { id, method, params } = value as Request;
      const body = params.body as Fields;
      const operationId = params.operationId;
      const reply = (out: { data: unknown } | { code: string }) =>
        send({
          jsonrpc: "2.0",
          id,
          result: {
            status: "code" in out ? "refused" : "ok",
            requestId: id,
            context,
            ...(operationId === undefined ? {} : { operationId }),
            ...out,
          },
        });
      if (method === "core.handshake")
        return reply({
          data: {
            protocolMajor,
            protocolMinor,
            maxFrameBytes,
            buildId: binding.buildId,
            ...context,
            capabilities: [
              "operation.log.append",
              "operation.log.labels",
              "operation.log.flush",
              ...Object.keys(requestShapes),
            ],
          },
        });
      if (!isDeepStrictEqual(params.context, context)) {
        socket.destroy();
        return;
      }
      if (method === "computer.member.observe") {
        // Go holds this read for five seconds.
        waits.add(setTimeout(() => reply({ data: { stopping: false } }), 5000));
        return;
      }
      if (method.startsWith("computer.member.")) return reply({ data: {} });
      if (method === "operation.log.labels")
        return reply({ data: { workspaces: [], saved: true } });
      if (method === "operation.log.flush")
        return reply({ data: { saved: true, drained: true } });
      if (method === "operation.log.append") {
        const entries = body.entries as unknown[];
        rows.push(...entries);
        return reply({
          data: { entries: entries.map(() => "kept"), saved: true },
        });
      }
      const shape = requestShapes[method];
      if (
        !shape ||
        !validate(shape, body) ||
        effects.includes(method) !== (operationId !== undefined)
      )
        return reply({ code: "TASK_INPUT_INVALID" });
      requests.push({ method, operationId, body });
      const out = answer(method, body, operationId);
      if (cut && method === "task.handoff.create") {
        cut = false;
        socket.destroy();
        return;
      }
      reply(out);
    };
    sockets.add(socket);
    socket.on("data", (bytes) => decoder.push(bytes, receive));
    socket.on("error", () => socket.destroy());
    socket.on("close", () => {
      sockets.delete(socket);
      for (const wait of waits) clearTimeout(wait);
    });
  }

  const server = net.createServer(serve);
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(socketPath, resolve);
  });
  return {
    requests,
    rows,
    connections: () => admitted,
    creates: () => created,
    messages: () => [...tasks.values()].flatMap((task) => task.messages),
    close: () =>
      new Promise<void>((resolve) => {
        for (const socket of sockets) socket.destroy();
        server.close(() => resolve());
      }),
  };
}
