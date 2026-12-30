// The gate every tool call goes through: admission, one dispatch, the judging of
// its answer against a Stop, an abort or a close, and its record in the log.
import { randomUUID } from "node:crypto";
import type { CallToolResult } from "@modelcontextprotocol/server";
import type { Context } from "../../bridge/wire.ts";
import type { OperationMetadata } from "../../operations/recorder";
import type { ComputerCall } from "../engine/computer.ts";
import { toolKinds } from "../answer/answers.ts";
import { encode, withoutEcho } from "../answer/outcome.ts";
import { explainAnswer } from "../answer/partial.ts";
import { stoppingOf, unlessOverdue } from "./lifecycle.ts";
import { closeLog, openLog } from "./log.ts";
import type { GoComputerMcpOptions } from "./options.ts";
import {
  explainedReadOnly,
  judged,
  readOnlyRefusal,
  refused,
  thrown,
  unknownOutcome,
  type Refuse,
} from "./refusal.ts";
import { sentEffects } from "./sent.ts";

export type RunTool = (
  metadata: OperationMetadata,
  signal: AbortSignal,
  operation: (
    call: ComputerCall,
    resent: boolean,
  ) => Promise<{ readonly status: string }>,
  operationId?: string,
  cancelOperationId?: string,
  effect?: boolean,
  // The call may have recorded something, so one that was cut is not known.
  changes?: boolean,
) => Promise<CallToolResult>;

type Gate = Readonly<{
  options: GoComputerMcpOptions;
  context: Context;
  stopping: () => Promise<boolean>;
  effects: ReturnType<typeof sentEffects>;
}>;

export function callGate(
  options: GoComputerMcpOptions,
  context: Context,
  stopping = stoppingOf(options?.lifecycle),
): RunTool {
  const gate = { options, context, stopping, effects: sentEffects() };
  return (
    metadata,
    signal,
    operation,
    operationId,
    cancelOperationId,
    effect = false,
    changes = effect,
  ) =>
    answerCall(
      gate,
      { metadata, signal, operationId, cancelOperationId, effect, changes },
      operation,
    );
}

type Asked = Readonly<{
  metadata: OperationMetadata;
  signal: AbortSignal;
  operationId: string | undefined;
  cancelOperationId: string | undefined;
  effect: boolean;
  changes: boolean;
}>;

// What a call is before anything is awaited: its request, its record in the log
// and the refusal this process can give it.
function openCall(
  { options, context, effects }: Gate,
  { metadata, operationId, cancelOperationId, effect }: Asked,
) {
  const started = performance.now();
  const effectID =
    effect && operationId !== undefined
      ? `${toolKinds[metadata.kind]!} ${operationId}`
      : undefined;
  const sending = {
    resent: effectID !== undefined && effects.has(effectID),
    mark: undefined as { calls: number } | undefined,
  };
  const call = Object.freeze({ requestId: randomUUID(), context });
  const finish = openLog(
    options,
    metadata,
    call.requestId,
    operationId,
    cancelOperationId,
  );
  const failure: Refuse = (status, code) =>
    refused(
      metadata.kind,
      call,
      operationId,
      cancelOperationId,
      status,
      code,
      sending.resent,
    );
  return { started, effectID, sending, call, finish, failure };
}

// The answer is the client's now: the effects and the log take it.
function closeCall(
  { effects }: Gate,
  { metadata }: Asked,
  { started, effectID, sending, finish }: ReturnType<typeof openCall>,
  result: CallToolResult,
): CallToolResult {
  const content = result.structuredContent;
  if (effectID !== undefined && sending.mark)
    effects.settle(
      effectID,
      sending.mark,
      (content as { status?: unknown } | undefined)?.status,
    );
  closeLog(finish, metadata, content, started);
  return /^computer_(?:workspace|shell|mutation)_/u.test(metadata.kind)
    ? withoutEcho(result)
    : result;
}

async function answerCall(
  gate: Gate,
  asked: Asked,
  operation: Parameters<RunTool>[2],
): Promise<CallToolResult> {
  const { options, stopping, effects } = gate;
  const { metadata, signal, effect } = asked;
  const lifecycle = options?.lifecycle;
  const opened = openCall(gate, asked);
  const { started, effectID, sending, call, finish, failure } = opened;
  if (signal.aborted) {
    finish(
      "refused",
      "computer_mcp_aborted_before_dispatch",
      performance.now() - started,
    );
    return failure("refused", "computer_mcp_aborted_before_dispatch");
  }
  let release: (() => void) | null | undefined;
  let dispatched = false;
  // Answered by a closing process while the engine still had the call.
  let cut = false;
  let result: CallToolResult;
  try {
    release = lifecycle?.enterHandler();
    if ((lifecycle && !release) || (await stopping())) {
      result = failure("refused", "COMPUTER_MCP_STOPPING");
    } else if (signal.aborted) {
      result = failure("refused", "computer_mcp_aborted_before_dispatch");
    } else {
      dispatched = true;
      // Asked again here: another call may have been sent since the start.
      if (effectID !== undefined)
        Object.assign(sending, effects.mark(effectID));
      const working = operation(call, sending.resent);
      const answer = await unlessOverdue(working, lifecycle);
      if (answer) {
        const response = explainAnswer(metadata.kind, answer, {
          resent: sending.resent,
          shellRefusal: options?.shellRefusal,
        });
        result = encode(response, response.status !== "ok");
      } else {
        cut = true;
        // The handler stays entered until the call itself returns.
        const done = release ?? (() => {});
        release = undefined;
        void working.then(done, done);
        result = failure(
          asked.changes ? "unknown" : "unavailable",
          "COMPUTER_MCP_STOPPING",
        );
      }
    }
  } catch (error) {
    result = thrown(error, dispatched, failure);
  } finally {
    // The original handler remains active through final outcome classification.
    // A returned wire reply can still become UNKNOWN at this adapter boundary.
    const finalStopping = await stopping();
    result = judged(
      result!,
      {
        cut,
        signal,
        finalStopping,
        dispatched,
        changes: asked.changes,
        lifecycle,
      },
      failure,
    );
    const retainUnknown = () => {
      if (effect && dispatched && unknownOutcome(result))
        options.onEffectUnknown?.();
    };
    retainUnknown();
    // A Read only refusal names the workspace as its owner does now. The
    // names are asked for only here, once the engine's refusal is judged: a
    // Stop during that wait cannot make it an unknown effect.
    const refusal = readOnlyRefusal(result);
    if (effect && refusal) {
      try {
        await options.refreshWorkspaceLabels?.();
      } catch {
        // The last names known, or the ID, serve.
      }
      result = explainedReadOnly(options, refusal, metadata, sending.resent);
    }
    try {
      release?.();
    } catch {
      result = failure(
        dispatched ? "unknown" : "refused",
        "COMPUTER_MCP_STOPPING",
      );
      retainUnknown();
    }
  }
  return closeCall(gate, asked, opened, result);
}
