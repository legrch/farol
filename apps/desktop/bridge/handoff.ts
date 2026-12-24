import { randomUUID } from "node:crypto";
import { BridgeError, type Client } from "./client.ts";
import type { ComputerCall } from "./computer.ts";
import { frame } from "./frame.ts";
import {
  validate,
  type Context,
  type Identity,
  type Json,
  type Outcome,
  type TaskHandoffCreate,
  type TaskHandoffFollow,
  type TaskHandoffListRequest,
  type TaskHandoffOperationRequest,
  type TaskHandoffResultRequest,
  type TaskHandoffStatus,
  type TaskHandoffStatusRequest,
  type TaskHandoffStop,
  type TaskReceipt,
} from "./wire.ts";

type Reads = {
  "task.handoff.catalogue": Record<string, never>;
  "task.handoff.list": TaskHandoffListRequest;
  "task.handoff.status": TaskHandoffStatusRequest;
  "task.handoff.result": TaskHandoffResultRequest;
  "task.handoff.operation": TaskHandoffOperationRequest;
};
type Effects = {
  "task.handoff.create": Omit<TaskHandoffCreate, "deadlineMillis">;
  "task.handoff.message": Omit<TaskHandoffFollow, "deadlineMillis">;
  "task.handoff.continue": Omit<TaskHandoffFollow, "deadlineMillis">;
  "task.handoff.stop": Omit<TaskHandoffStop, "deadlineMillis">;
};
export type HandoffReadMethod = keyof Reads;
export type HandoffEffectMethod = keyof Effects;
export type HandoffMethod = HandoffReadMethod | HandoffEffectMethod;

// The request and response shape of each method.
const shapes: Readonly<Record<HandoffMethod, readonly [string, string]>> = {
  "task.handoff.catalogue": ["Empty", "TaskHandoffCatalogue"],
  "task.handoff.list": ["TaskHandoffListRequest", "TaskHandoffList"],
  "task.handoff.status": ["TaskHandoffStatusRequest", "TaskHandoffStatus"],
  "task.handoff.result": ["TaskHandoffResultRequest", "TaskHandoffResult"],
  "task.handoff.operation": [
    "TaskHandoffOperationRequest",
    "TaskHandoffOperation",
  ],
  "task.handoff.create": ["TaskHandoffCreate", "TaskHandoffMutation"],
  "task.handoff.message": ["TaskHandoffFollow", "TaskHandoffMutation"],
  "task.handoff.continue": ["TaskHandoffFollow", "TaskHandoffMutation"],
  "task.handoff.stop": ["TaskHandoffStop", "TaskHandoffStopped"],
};
// A turn in one of these has ended.
const ended: ReadonlySet<string> = new Set([
  "completed",
  "failed",
  "interrupted",
  "needs_input",
]);

// Why a status that was asked for evidence carries none: an ended turn whose
// work could not be read, or no turn that is seen to have ended.
function whyNoEvidence({
  row,
  reference,
  observed,
}: TaskHandoffStatus): Pick<Outcome, "status" | "code"> {
  return observed &&
    !row.pending &&
    ended.has(row.lifecycle) &&
    reference.threadId &&
    reference.turnId
    ? { status: "unknown", code: "TASK_OBSERVATION_UNKNOWN" }
    : { status: "refused", code: "TASK_STATE_REFUSED" };
}

const methods = Object.keys(shapes) as HandoffMethod[];
const reads = [
  "task.handoff.catalogue",
  "task.handoff.list",
  "task.handoff.status",
  "task.handoff.result",
  "task.handoff.operation",
] as const;
const isRead = (method: HandoffMethod): boolean =>
  (reads as readonly HandoffMethod[]).includes(method);

// Go's execution lease: an effect expires with it. The request names no timeout,
// so the connector waits for Go to reach it behind the calls sent before.
const effectMillis = 15_000;

export type HandoffResult = Readonly<{
  status: Outcome["status"];
  requestId: string;
  context: Context;
  operationId?: string;
  data?: object;
  code?: string;
  retry?: "never";
}>;

// Every field some answer holds; the shape of the method says which are there.
type Answer = Readonly<{
  taskId?: string;
  dispatchId?: string;
  operationId?: string;
  accepted?: boolean;
  requested?: boolean;
  receipt?: TaskReceipt;
  row?: Readonly<{ taskId: string }>;
  rows?: readonly Readonly<{ taskId: string }>[];
}>;

// An answer about another task, turn or operation than the one asked for.
function crossed(
  method: HandoffMethod,
  asked: Readonly<Record<string, unknown>>,
  operationId: string | undefined,
  answer: Answer,
  status: Outcome["status"],
): boolean {
  switch (method) {
    case "task.handoff.catalogue":
      return false;
    case "task.handoff.list":
      return (
        answer.rows!.length > ((asked.limit as number | undefined) ?? 50) ||
        new Set(answer.rows!.map((row) => row.taskId)).size !==
          answer.rows!.length
      );
    case "task.handoff.status":
      return answer.row!.taskId !== asked.taskId;
    case "task.handoff.result":
      return (
        answer.taskId !== asked.taskId || answer.dispatchId !== asked.dispatchId
      );
    case "task.handoff.operation":
      return answer.operationId !== asked.operationId;
    // A turn is named after the operation that started it.
    case "task.handoff.create":
      return (
        (answer.dispatchId !== undefined &&
          answer.dispatchId !== operationId) ||
        (status === "ok" && !answer.accepted)
      );
    case "task.handoff.continue":
      return (
        answer.taskId !== asked.taskId ||
        (status === "ok" &&
          (!answer.accepted || answer.dispatchId !== operationId))
      );
    case "task.handoff.message":
      return (
        answer.taskId !== asked.taskId ||
        (status === "ok" &&
          (!answer.accepted ||
            (answer.dispatchId !== undefined &&
              answer.dispatchId !== asked.dispatchId)))
      );
    case "task.handoff.stop":
      return (
        answer.taskId !== asked.taskId || (status === "ok" && !answer.requested)
      );
  }
}

const safeCode = (code: unknown): code is string =>
  typeof code === "string" && /^[A-Za-z][A-Za-z0-9_]{0,127}$/u.test(code);

// What of the handoff a backend offers, as Go's connector list has it: each
// method named once, and an effect only beside all the reads, since a lost
// answer is settled by reading and never by sending the effect again. Undefined
// for any other set: none of it is offered then.
export function handoffOffered(
  capabilities: readonly string[],
): ReadonlySet<HandoffMethod> | undefined {
  const named = capabilities.filter((name): name is HandoffMethod =>
    (methods as string[]).includes(name),
  );
  const offered = new Set(named);
  return offered.size === named.length &&
    (named.every(isRead) || reads.every((name) => offered.has(name)))
    ? offered
    : undefined;
}

export function handoffBridge(
  client: Pick<Client, "request">,
  identity: Identity,
): HandoffBridge | undefined {
  const offered = validate("Identity", identity)
    ? handoffOffered(identity.capabilities)
    : undefined;
  if (!offered) throw new BridgeError("refused", "TASK_CAPABILITY_UNAVAILABLE");
  return offered.size
    ? new HandoffBridge(client, identity, offered)
    : undefined;
}

// Codec only; the Go owner decides, stores and executes. Each call sends one
// request: nothing here repeats a request or chooses an operation ID.
export class HandoffBridge {
  private readonly context: Context;
  constructor(
    private readonly client: Pick<Client, "request">,
    identity: Identity,
    private readonly served: ReadonlySet<HandoffMethod>,
  ) {
    this.context = Object.freeze({
      profileId: identity.profileId,
      backendGeneration: identity.backendGeneration,
    });
  }

  serves(method: HandoffMethod): boolean {
    return this.served.has(method);
  }

  read<M extends HandoffReadMethod>(
    method: M,
    input: Reads[M],
    call: ComputerCall,
  ): Promise<HandoffResult> {
    return this.request(method, input, call);
  }

  effect<M extends HandoffEffectMethod>(
    method: M,
    input: Effects[M],
    operationId: string,
    call: ComputerCall,
  ): Promise<HandoffResult> {
    return this.request(method, input, call, operationId);
  }

  // The status, with the text of its current turn and what its ended turn
  // reported where the caller asked for them. What cannot be told is named beside
  // the status, which still holds.
  async status(
    input: TaskHandoffStatusRequest & { includeResult?: boolean },
    call: ComputerCall,
  ): Promise<HandoffResult> {
    const status = await this.read(
      "task.handoff.status",
      {
        taskId: input.taskId,
        ...(input.includeEvidence ? { includeEvidence: true } : {}),
      },
      call,
    );
    if (status.status !== "ok") return status;
    const found = status.data as TaskHandoffStatus;
    const also = (more: object): HandoffResult => ({
      ...status,
      data: { ...status.data, ...more },
    });
    // An absent field alone would read as a turn that did nothing.
    const noEvidence =
      input.includeEvidence && !found.evidence
        ? { evidenceUnavailable: whyNoEvidence(found) }
        : undefined;
    if (!input.includeResult) return noEvidence ? also(noEvidence) : status;
    const dispatchId = found.row.dispatchId;
    if (!dispatchId)
      return also({
        ...noEvidence,
        resultUnavailable: { status: "refused", code: "TASK_STATE_REFUSED" },
      });
    const result = await this.read(
      "task.handoff.result",
      { taskId: input.taskId, dispatchId },
      { ...call, requestId: randomUUID() },
    );
    return also({
      ...noEvidence,
      ...(result.status === "ok"
        ? { result: result.data }
        : {
            resultUnavailable: { status: result.status, code: result.code },
          }),
    });
  }

  private async request(
    method: HandoffMethod,
    input: object,
    call: ComputerCall,
    operationId?: string,
  ): Promise<HandoffResult> {
    const effect = !isRead(method);
    // What is not known after a request was sent.
    const unproven = effect
      ? "TASK_OUTCOME_UNKNOWN"
      : "TASK_OBSERVATION_UNKNOWN";
    const answer = (
      status: Outcome["status"],
      code?: string,
      data?: object,
    ): HandoffResult =>
      Object.freeze({
        status,
        requestId: call.requestId,
        context: this.context,
        ...(operationId === undefined ? {} : { operationId }),
        ...(data === undefined ? {} : { data }),
        ...(code === undefined ? {} : { code }),
        ...(status === "ok" ? {} : { retry: "never" as const }),
      });
    if (!this.serves(method))
      return answer("refused", "connector_method_unsupported");
    const [requestShape, responseShape] = shapes[method];
    const body: Record<string, unknown> = {
      ...input,
      ...(effect ? { deadlineMillis: String(Date.now() + effectMillis) } : {}),
    };
    try {
      if (
        !validate("id", call.requestId) ||
        call.context.profileId !== this.context.profileId ||
        call.context.backendGeneration !== this.context.backendGeneration ||
        !validate(requestShape, body) ||
        (effect && !validate("id", operationId))
      )
        throw Error();
      frame({
        jsonrpc: "2.0",
        id: call.requestId,
        method,
        params: {
          body,
          context: this.context,
          ...(operationId === undefined ? {} : { operationId }),
        },
      });
    } catch {
      return answer("refused", "TASK_INPUT_INVALID");
    }
    let out: Outcome;
    try {
      out = await this.client.request(method, body as Json, {
        id: call.requestId,
        ...(operationId === undefined ? {} : { operationId }),
      });
    } catch (error) {
      // The connector refuses a repeat of a request it still waits for: that
      // one may be running, so the repeat is no refusal of the operation.
      return error instanceof BridgeError &&
        safeCode(error.code) &&
        !(effect && error.code === "duplicate_operation_id")
        ? answer(error.state, error.code)
        : answer("unknown", unproven);
    }
    if (
      !validate("Outcome", out) ||
      out.requestId !== call.requestId ||
      out.operationId !== operationId ||
      out.context.profileId !== this.context.profileId ||
      out.context.backendGeneration !== this.context.backendGeneration ||
      (out.status === "ok"
        ? out.code !== undefined || out.data === undefined
        : !safeCode(out.code)) ||
      (out.data !== undefined && !validate(responseShape, out.data))
    )
      return answer("unknown", unproven);
    if (out.data === undefined) return answer(out.status, out.code);
    const data = out.data as unknown as Answer;
    // An effect is as certain as its receipt, whatever the envelope says; the
    // receipt read back by operation ID is only data.
    let status = out.status;
    let code = out.code;
    const receipt = effect ? data.receipt! : undefined;
    if (receipt && receipt.state !== "known") {
      status =
        out.status === "unknown" || receipt.state === "outcome_unknown"
          ? "unknown"
          : "refused";
      code ??=
        receipt.code ||
        (status === "unknown" ? unproven : "TASK_STATE_REFUSED");
    } else if (receipt && status !== "ok") return answer("unknown", unproven);
    if (crossed(method, body, operationId, data, status))
      return answer("unknown", unproven);
    // A receipt can carry the worker's whole text. Only a status read gives
    // that text out, where it was asked for.
    const shown = structuredClone(out.data) as {
      receipt?: { result?: string };
    };
    delete shown.receipt?.result;
    return answer(status, code, shown);
  }
}
