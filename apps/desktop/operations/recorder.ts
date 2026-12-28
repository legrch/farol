import { z } from "zod";
import {
  NativeRefusalReasonSchema,
  type NativeRefusalReason,
} from "../ipc/operations/refusal";
import type { OperationRejection } from "../ipc/operations/snapshot";
import {
  OperationMetadataSchema,
  OperationOutcomeSchema,
  OperationDurationSchema,
  OperationReferenceSchema,
  OperationLabelSchema,
  type OperationEntry,
  type OperationReference,
  type WorkspaceReadDiagnosticSchema,
} from "../ipc/operations/row";
import { operationKinds } from "../ipc/operations/kinds";
import { closedWord } from "./answer";

/** Adapter workspace values are unresolved IDs, never display labels. The
 * recorder resolves them against owner configuration before any sink sees them. */
export type OperationMetadata = Pick<OperationEntry, "source"> & {
  kind: string;
  requestId?: string | undefined;
  readDiagnostic?: z.infer<typeof WorkspaceReadDiagnosticSchema> | undefined;
  diagnosticBinding?: string | undefined;
  target: Omit<
    OperationEntry["target"],
    "command" | "handle" | "workspaceIdentity"
  > & {
    command?: string | undefined;
    handle?: string | undefined;
  };
};
export type ExecutionReferences = Readonly<{
  operationRef: OperationReference | null;
  subjectRef: OperationReference | null;
}>;
const WorkspaceIdentifierSchema = z
  .string()
  .min(1)
  .max(160)
  .regex(/^[\p{L}\p{M}\p{N} ._()@-]+$/u);

export const OperationWorkspaceLabelsSchema = z
  .array(
    z.strictObject({
      workspaceId: WorkspaceIdentifierSchema,
      label: OperationLabelSchema,
    }),
  )
  .max(128);
/** What an action answered or threw, or the terminal frames of a model stream,
 * each as its closed view (operations/answer). The log owner reads from it how
 * the operation ended. */
export type OperationReport =
  | Readonly<{ answered: Readonly<{ value: unknown; rejected?: true }> }>
  | Readonly<{ thrown: true }>
  | Readonly<{
      stream: Readonly<{
        first?: unknown;
        repeated: boolean;
        broken: boolean;
      }>;
    }>;
/** How an operation ended: the caller's own statement, or a report. */
export type OperationStatement = OperationEntry["outcome"] | OperationReport;
/** Injected at the adapter which owns the operation. Never accepts payloads.
 * Implementations must be total observers: use createTotalOperationsRecorder
 * at the recorder boundary so no method or finish handle throws or rejects. */
export interface OperationsRecorder {
  beginExecution?(
    metadata: OperationMetadata,
    references: ExecutionReferences,
  ): (
    said: OperationStatement,
    code: string | null,
    durationMs: number,
    nativeRefusalReason?: NativeRefusalReason,
  ) => void;
  begin?(
    metadata: OperationMetadata,
  ): (
    said: OperationStatement,
    code: string | null,
    durationMs: number,
  ) => void;
  record(
    metadata: OperationMetadata,
    said: OperationStatement,
    code: string | null,
    durationMs: number,
  ): void;
}

const maxRecentRejections = 5;
const maxRejectionIssues = 4;
const maxRejectionPath = 8;
// Must not exceed OperationRejectionSchema's path bound, or persisted
// diagnostics would fail to parse on the next read.
const maxRejectionPathLength = 120;
const identifier = /^[A-Za-z_][A-Za-z0-9_]{0,39}$/u;

/** Non-sensitive facts only: a kind from the closed vocabulary, schema paths
 * (property names from the schema, never data values) and issue codes. */
function describeRejection(
  error: z.ZodError,
  metadata: unknown,
): OperationRejection {
  let kind = "unparsed";
  try {
    const candidate = (metadata as { kind?: unknown } | null)?.kind;
    if (
      typeof candidate === "string" &&
      (operationKinds as readonly string[]).includes(candidate)
    )
      kind = candidate;
  } catch {
    // A hostile getter leaves the kind unparsed.
  }
  const clamp = (path: string) =>
    path.length <= maxRejectionPathLength
      ? path
      : `${path.slice(0, maxRejectionPathLength - 1)}…`;
  return {
    kind,
    issues: error.issues.slice(0, maxRejectionIssues).map((issue) => ({
      path: clamp(
        issue.path
          .slice(0, maxRejectionPath)
          .map((part) =>
            typeof part === "number"
              ? "#"
              : typeof part === "string" && identifier.test(part)
                ? part
                : "?",
          )
          .join(".") || "(root)",
      ),
      code: String(issue.code).slice(0, 40),
    })),
  };
}

/** The log owner resolves a workspace by its exact identifier, so it is kept as
 * the caller gave it, beside the validated rest of the target. */
function recordableMetadata(metadata: OperationMetadata): OperationMetadata {
  const { workspace, ...target } =
    metadata.target as OperationMetadata["target"] & {
      workspaceIdentity?: unknown;
    };
  delete target.workspaceIdentity;
  const safe = OperationMetadataSchema.parse({
    ...metadata,
    target: {
      ...target,
      ...(target.command === undefined
        ? {}
        : { command: target.command === "git" ? "git" : "other" }),
      ...(target.handle === undefined ? {} : { handle: "unrecognized" }),
    },
  });
  return workspace === undefined
    ? safe
    : { ...safe, target: { ...safe.target, workspace } };
}

type Finish = (
  said: OperationStatement,
  code: string | null,
  durationMs: number,
  nativeRefusalReason?: NativeRefusalReason,
) => void;
type Labels = readonly { workspaceId: string; label: string }[];

/** Untrusted observer implementation; even a synchronous API may reject. */
export interface RecorderSink {
  begin?(metadata: OperationMetadata): unknown;
  beginExecution?(
    ...args: Parameters<NonNullable<OperationsRecorder["beginExecution"]>>
  ): unknown;
  record(...args: Parameters<OperationsRecorder["record"]>): unknown;
  setWorkspaceLabels?(workspaces: Labels): unknown;
}

/** All methods return synchronously and never throw or expose a rejection.
 * A failed begin returns an inert finish handle, without retry or fallback. */
export interface TotalOperationsRecorder extends OperationsRecorder {
  beginExecution: NonNullable<OperationsRecorder["beginExecution"]>;
  begin(metadata: OperationMetadata): Finish;
  setWorkspaceLabels(workspaces: Labels): void;
  diagnostics(): {
    writeFailures: number;
    droppedEntries: number;
    unrecordedUncertainEntries: number;
    rejectedMetadata: number;
    recentRejections: OperationRejection[];
  };
}

const inert: Finish = () => {};

/** The single failure boundary for recorder implementations and their handles. */
export function createTotalOperationsRecorder(
  sink: RecorderSink,
  diagnosticsChanged: () => void = () => {},
): TotalOperationsRecorder {
  let writeFailures = 0;
  let droppedEntries = 0;
  let unrecordedUncertainEntries = 0;
  let rejectedMetadata = 0;
  const recentRejections: OperationRejection[] = [];
  // A schema rejection is not a disk problem: it is counted on its own, while
  // the entry is still recorded as not persisted.
  // Workspace labels are not operation metadata, so their ZodError stays a
  // write failure (`metadataRejection` false).
  const failed = (
    said?: OperationStatement,
    error?: unknown,
    metadata?: unknown,
    metadataRejection = true,
  ) => {
    if (metadataRejection && error instanceof z.ZodError) {
      rejectedMetadata++;
      recentRejections.push(describeRejection(error, metadata));
      if (recentRejections.length > maxRecentRejections)
        recentRejections.splice(
          0,
          recentRejections.length - maxRecentRejections,
        );
    } else writeFailures++;
    if (said !== undefined) droppedEntries++;
    // A report's outcome is not known here.
    if (typeof said === "object" || said === "pending" || said === "unknown")
      unrecordedUncertainEntries++;
    try {
      // Notification is observational too, and must not recurse on failure.
      void Promise.resolve(diagnosticsChanged()).catch(() => {});
    } catch {
      // Counters remain available even when scheduling diagnostics fails.
    }
  };
  const observe = (
    action: () => unknown,
    said: OperationStatement | undefined,
    metadata?: unknown,
    metadataRejection = true,
  ): void => {
    const unavailable = (error?: unknown) =>
      failed(said, error, metadata, metadataRejection);
    try {
      void Promise.resolve(action()).catch(unavailable);
    } catch (error) {
      unavailable(error);
    }
  };
  /** A statement as it may leave: a closed outcome and a closed word. */
  const statement = (
    said: OperationStatement,
    code: string | null,
  ): [OperationStatement, string | null] =>
    typeof said === "object"
      ? [said, null]
      : [
          OperationOutcomeSchema.parse(said),
          code === null || code === undefined ? null : closedWord(code),
        ];
  const duration = (durationMs: number) =>
    OperationDurationSchema.parse(Math.max(0, Math.round(durationMs)));
  const recorder: TotalOperationsRecorder = {
    beginExecution(metadata, references) {
      try {
        const safe = recordableMetadata(metadata);
        const refs = {
          operationRef:
            references.operationRef === null
              ? null
              : OperationReferenceSchema.parse(references.operationRef),
          subjectRef:
            references.subjectRef === null
              ? null
              : OperationReferenceSchema.parse(references.subjectRef),
        };
        if (!sink.beginExecution) return recorder.begin(safe);
        const finish = sink.beginExecution(safe, refs);
        if (typeof finish !== "function") {
          void Promise.resolve(finish).catch(() => {});
          failed("pending");
          return inert;
        }
        return (said, code, durationMs, reason) => {
          observe(
            () =>
              finish(
                ...statement(said, code),
                duration(durationMs),
                // A word of the closed list, or that there was none.
                reason === undefined
                  ? undefined
                  : (NativeRefusalReasonSchema.safeParse(reason).data ??
                      "unclassified"),
              ),
            said,
            metadata,
          );
        };
      } catch (error) {
        failed("pending", error, metadata);
        return inert;
      }
    },
    begin(metadata) {
      try {
        const safe = recordableMetadata(metadata);
        if (!sink.begin)
          return (said, code, durationMs) =>
            recorder.record(metadata, said, code, durationMs);
        const finish = sink.begin(safe);
        if (typeof finish !== "function") {
          // An async begin cannot supply a synchronous handle. Consume any
          // rejection, count this start once, and never resume it later.
          void Promise.resolve(finish).catch(() => {});
          failed("pending");
          return inert;
        }
        return (said, code, durationMs) => {
          observe(
            () => {
              // Configuration receipts may enrich the target before settlement.
              // Revalidate that target without letting source/kind change mid-flight.
              safe.target = recordableMetadata({
                ...safe,
                target: metadata.target,
              }).target;
              // The read's refusal may enrich its lifecycle; correlation
              // remains the ID fixed at begin time.
              const { readDiagnostic, diagnosticBinding } =
                recordableMetadata(metadata);
              if (readDiagnostic && diagnosticBinding) {
                safe.readDiagnostic = readDiagnostic;
                safe.diagnosticBinding = diagnosticBinding;
              }
              return finish(...statement(said, code), duration(durationMs));
            },
            said,
            metadata,
          );
        };
      } catch (error) {
        failed("pending", error, metadata);
        return inert;
      }
    },
    record(metadata, said, code, durationMs) {
      observe(
        () =>
          sink.record(
            recordableMetadata(metadata),
            ...statement(said, code),
            duration(durationMs),
          ),
        said,
        metadata,
      );
    },
    setWorkspaceLabels(workspaces) {
      observe(
        () => {
          return sink.setWorkspaceLabels?.(
            OperationWorkspaceLabelsSchema.parse(
              workspaces.map(({ workspaceId, label }) => ({
                workspaceId,
                label,
              })),
            ),
          );
        },
        undefined,
        undefined,
        false,
      );
    },
    diagnostics: () => ({
      writeFailures,
      droppedEntries,
      unrecordedUncertainEntries,
      rejectedMetadata,
      recentRejections: recentRejections.map((entry) => ({
        kind: entry.kind,
        issues: entry.issues.map((issue) => ({ ...issue })),
      })),
    }),
  };
  return recorder;
}
