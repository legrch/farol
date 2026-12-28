// The log of one operation: what is written as a call begins and as it ends.
import type { CallToolResult } from "@modelcontextprotocol/server";
import { NativeRefusalReasonSchema } from "../../ipc/operations/refusal";
import { WorkspaceReadDiagnosticSchema } from "../../ipc/operations/row";
import { answered } from "../../operations/observe";
import type {
  OperationMetadata,
  OperationStatement,
} from "../../operations/recorder";
import type { GoComputerMcpOptions } from "./options.ts";

// The command a call starts or acts on, where the process knows its own origin.
function processReferences(
  origin: GoComputerMcpOptions["executionOrigin"],
  kind: OperationMetadata["kind"],
  operationId: string | undefined,
  cancelOperationId: string | undefined,
) {
  const reference = (id: string) =>
    origin && {
      owner: "computer.process" as const,
      operationId: id,
      buildId: origin.buildId,
      runtimeId: origin.runtimeId,
      ...(origin.backendGeneration === undefined
        ? {}
        : { backendGeneration: origin.backendGeneration }),
      binding: "requested" as const,
    };
  const processOperation =
    kind === "computer_shell_start" ||
    kind === "computer_shell_read" ||
    kind === "computer_shell_cancel";
  return origin && processOperation && operationId
    ? {
        operationRef:
          kind === "computer_shell_start"
            ? reference(operationId)!
            : cancelOperationId
              ? reference(cancelOperationId)!
              : null,
        subjectRef:
          kind === "computer_shell_start" ? null : reference(operationId)!,
      }
    : undefined;
}

/** Records the start of a call and answers what records its end. */
export function openLog(
  options: GoComputerMcpOptions,
  metadata: OperationMetadata,
  requestId: string,
  operationId: string | undefined,
  cancelOperationId: string | undefined,
) {
  const references = processReferences(
    options.executionOrigin,
    metadata.kind,
    operationId,
    cancelOperationId,
  );
  if (
    metadata.kind === "computer_workspace_read" ||
    metadata.kind.startsWith("coding_")
  )
    metadata.requestId = requestId;
  return (
    (references &&
      options.operations?.beginExecution?.(metadata, references)) ??
    options.operations?.begin?.(metadata) ??
    ((said: OperationStatement, code: string | null, durationMs: number) =>
      options.operations?.record(metadata, said, code, durationMs))
  );
}

/** Records how the call ended, from the answer the client gets. */
export function closeLog(
  finish: ReturnType<typeof openLog>,
  metadata: OperationMetadata,
  content: CallToolResult["structuredContent"],
  started: number,
): void {
  // The log owner keeps the diagnostic only for the read's own path refusal.
  if (
    metadata.kind === "computer_workspace_read" &&
    content &&
    typeof content === "object" &&
    "refusal" in content &&
    content.refusal &&
    typeof content.refusal === "object"
  ) {
    const refusal = content.refusal as {
      stage?: unknown;
      reason?: unknown;
      diagnosticBinding?: unknown;
    };
    const diagnostic = WorkspaceReadDiagnosticSchema.safeParse({
      stage: refusal.stage,
      reason: refusal.reason,
    });
    if (
      diagnostic.success &&
      typeof refusal.diagnosticBinding === "string" &&
      /^[a-f0-9]{64}$/u.test(refusal.diagnosticBinding)
    ) {
      metadata.readDiagnostic = diagnostic.data;
      metadata.diagnosticBinding = refusal.diagnosticBinding;
    }
  }
  finish(
    answered(content),
    null,
    performance.now() - started,
    NativeRefusalReasonSchema.safeParse(
      content && typeof content === "object" && "nativeRefusalReason" in content
        ? content.nativeRefusalReason
        : undefined,
    ).data,
  );
}
