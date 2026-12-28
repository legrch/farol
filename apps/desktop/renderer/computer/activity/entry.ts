import type { OperationEntry } from "../../../ipc/operations/row";

export type ActivityEntry = Readonly<{
  /** Current host writer still owns this exact lifecycle; not durable proof. */
  inFlight?: true;
  lifecycle?: OperationEntry["lifecycle"];
  source?: OperationEntry["source"];
  outcome?: OperationEntry["outcome"];
  target?: OperationEntry["target"];
  durationMs?: number | null;
  operationRef?: Extract<
    OperationEntry,
    { schema: "farol.operation/2" }
  >["operationRef"];
  subjectRef?: Extract<
    OperationEntry,
    { schema: "farol.operation/2" }
  >["subjectRef"];
  exit?: Extract<OperationEntry, { schema: "farol.operation/2" }>["exit"];
  executionFacts?: Extract<
    OperationEntry,
    { schema: "farol.operation/2" }
  >["executionFacts"];
  nativeRefusalReason?: Extract<
    OperationEntry,
    { schema: "farol.operation/2" }
  >["nativeRefusalReason"];
  auditDetails?: Extract<
    OperationEntry,
    { schema: "farol.operation/2" }
  >["auditDetails"];
  id: string;
  taskId: string;
  turnId: string;
  generation: number;
  label: string;
  kind: string;
  at: number;
  phase: string | null;
  operation: string | null;
  code: string | null;
}>;
