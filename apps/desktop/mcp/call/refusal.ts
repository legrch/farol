// The refusal of a tool: the answer a call gets when this process gives it, what
// a Stop or a close makes of an answer, and the words of a Read only refusal.
import type { CallToolResult } from "@modelcontextprotocol/server";
import { BridgeError } from "../../bridge/errors.ts";
import { validate } from "../../bridge/wire.ts";
import type { OperationMetadata } from "../../operations/recorder";
import type { ComputerCall } from "../engine/computer.ts";
import { encode, explainReadOnlyRefusal } from "../answer/outcome.ts";
import { explainAnswer } from "../answer/partial.ts";
import type { GoComputerMcpOptions } from "./options.ts";

export type Refuse = (
  status: BridgeError["state"],
  code: string,
) => CallToolResult;

export function refused(
  kind: OperationMetadata["kind"],
  call: ComputerCall,
  operationId: string | undefined,
  cancelOperationId: string | undefined,
  status: BridgeError["state"],
  code: string,
  resent: boolean,
): CallToolResult {
  return encode(
    explainAnswer(
      kind,
      {
        ...call,
        ...(operationId === undefined ? {} : { operationId }),
        ...(cancelOperationId === undefined ? {} : { cancelOperationId }),
        status,
        code,
        retry: "never",
      },
      { resent },
    ),
    true,
  );
}

// Bridge-returned classified outcomes remain intact. An unexpected throw
// after dispatch has no proven outcome and must not be retried.
export function thrown(
  error: unknown,
  dispatched: boolean,
  failure: Refuse,
): CallToolResult {
  return error instanceof BridgeError && validate("text", error.code)
    ? failure(error.state, error.code)
    : failure(
        dispatched ? "unknown" : "refused",
        "computer_mcp_handler_failed",
      );
}

const said = (result: CallToolResult) =>
  result.structuredContent as
    { status?: unknown; code?: string; data?: unknown } | undefined;

/** The answer of a call, judged again once the handler is about to return. */
export function judged(
  result: CallToolResult,
  state: Readonly<{
    cut: boolean;
    signal: AbortSignal;
    finalStopping: boolean;
    dispatched: boolean;
    changes: boolean;
    lifecycle: GoComputerMcpOptions["lifecycle"];
  }>,
  failure: Refuse,
): CallToolResult {
  const { cut, signal, finalStopping, dispatched, changes, lifecycle } = state;
  // The engine ends what a Stop overtakes and says so itself: that answer
  // is classified already and stays.
  const refusedByEngine = () =>
    dispatched &&
    said(result)?.status === "refused" &&
    said(result)?.code === "COMPUTER_MCP_STOPPING";
  if (!cut && (signal.aborted || (finalStopping && !refusedByEngine())))
    result = failure(
      dispatched ? "unknown" : "refused",
      signal.aborted
        ? dispatched
          ? "computer_mcp_aborted_after_dispatch"
          : "computer_mcp_aborted_before_dispatch"
        : "COMPUTER_MCP_STOPPING",
    );
  // A closing process that got no outcome of a read has read nothing.
  if (
    !changes &&
    dispatched &&
    lifecycle?.closing &&
    said(result)?.status === "unknown" &&
    said(result)?.data === undefined
  )
    result = failure("unavailable", said(result)!.code!);
  return result;
}

export function unknownOutcome(result: CallToolResult): boolean {
  const content = result.structuredContent;
  return (
    content !== null &&
    typeof content === "object" &&
    "status" in content &&
    content.status === "unknown"
  );
}

export function readOnlyRefusal(
  result: CallToolResult,
): { status: string; refusalReason?: string } | undefined {
  const refusal = said(result) as
    { status: string; refusalReason?: string } | undefined;
  return refusal?.status === "refused" &&
    refusal.refusalReason === "workspace_read_only"
    ? refusal
    : undefined;
}

function workspaceName(
  options: GoComputerMcpOptions,
  workspaceId: string,
): string {
  try {
    const label = options.workspaceLabel?.(workspaceId);
    return typeof label === "string" && /^[^\p{Cc}]{1,120}$/u.test(label)
      ? label
      : workspaceId;
  } catch {
    return workspaceId;
  }
}

/** The Read only refusal of an effect, naming the workspace as its owner does. */
export function explainedReadOnly(
  options: GoComputerMcpOptions,
  refusal: { status: string; refusalReason?: string },
  metadata: OperationMetadata,
  resent: boolean,
): CallToolResult {
  return encode(
    explainReadOnlyRefusal(
      refusal,
      workspaceName(options, metadata.target.workspace!),
      metadata.kind === "computer_workspace_remove" ? "removed" : "wrote",
      resent,
    ),
    true,
  );
}
