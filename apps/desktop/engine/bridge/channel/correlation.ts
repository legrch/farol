// The checks of an answer against the request it names: whether it belongs to
// it, whether it came in time, and what follows. Nothing is changed here;
// pending.ts acts on the verdict.
import type { Pending } from "../call.ts";
import { activityOf, type ResponseCorrelation } from "../process/lifecycle.ts";
import {
  diagnosticObservation,
  matchesDiagnostic,
  type DiagnosticObservation,
} from "../observation.ts";
import {
  validate,
  type Context,
  type Outcome,
  type Response,
} from "../wire.ts";

/** What of an answer is not what the request asked with, if anything. */
export function mismatchOf(
  result: Outcome,
  id: Response["id"],
  context: Context | undefined,
  operationId?: string,
): ResponseCorrelation["mismatch"] | undefined {
  if (result.requestId !== id) return "request";
  if (result.operationId !== operationId) return "operation";
  if (context) {
    if (result.context.profileId !== context.profileId) return "profile";
    if (result.context.backendGeneration !== context.backendGeneration)
      return "generation";
  }
  return undefined;
}

// Only another call still pending at receipt can be recognized here.
// Never preserve the identities of calls that have already ended.
export function operationDifference(
  pending: Pending,
  received: string | undefined,
  underWay: Iterable<Pending>,
): NonNullable<ResponseCorrelation["operation"]> {
  if (received === undefined) return "missing";
  for (const other of underWay) {
    if (other !== pending && other.operationId === received)
      return "other-pending";
  }
  return pending.operationId === undefined ? "unexpected" : "different";
}

export type Verdict =
  // Not the answer of this request: the connection ends.
  | Readonly<{ is: "crossed"; correlation: ResponseCorrelation }>
  // Too late to be believed: the connection ends.
  | Readonly<{ is: "late" }>
  // A diagnostic that came late and is what was asked: it is dropped.
  | Readonly<{ is: "expired"; original: DiagnosticObservation }>
  | Readonly<{ is: "fault"; code: string }>
  | Readonly<{ is: "answer"; result: Outcome }>;

export function judgeAnswer(
  response: Response,
  pending: Pending,
  context: Context | undefined,
  underWay: Iterable<Pending>,
): Verdict {
  // A poll with a receiver for its late answer hands out no command: what comes
  // before its expiry ran is still its answer, whatever it says.
  const latePoll = pending.late === undefined && isLate(pending, pending.poll);
  const lateDiagnostic =
    isLate(pending, pending.observation) ||
    isLate(pending, pending.healthObservation);
  const { result } = response;
  if (!result)
    return latePoll || lateDiagnostic
      ? { is: "late" }
      : { is: "fault", code: response.error?.message ?? "protocol_refused" };
  const mismatch = mismatchOf(
    result,
    response.id,
    context,
    pending.operationId,
  );
  if (mismatch)
    return {
      is: "crossed",
      correlation: {
        lane: "pending",
        mismatch,
        ...(mismatch === "operation"
          ? {
              activity: activityOf(pending.method),
              operation: operationDifference(
                pending,
                result.operationId,
                underWay,
              ),
            }
          : {}),
      },
    };
  // Observation of an empty original poll grants no effect authority.
  // A late command is refused here even if its own budget is still live.
  if (pending.poll && latePoll && !emptyPoll(result, pending.poll.shape))
    return { is: "late" };
  if (lateDiagnostic) {
    const original = diagnosticObservation(pending);
    return original && matchesDiagnostic(result, original)
      ? { is: "expired", original }
      : { is: "late" };
  }
  return { is: "answer", result };
}

function isLate(
  pending: Pending,
  asked: Readonly<{ deadlineMillis: number }> | undefined,
): boolean {
  return (
    asked !== undefined &&
    (pending.timeoutCheck !== undefined || Date.now() >= asked.deadlineMillis)
  );
}

function emptyPoll(
  result: Outcome,
  shape: NonNullable<Pending["poll"]>["shape"],
): boolean {
  return (
    result.status === "ok" &&
    validate(shape, result.data) &&
    (result.data as { command?: unknown }).command === undefined
  );
}
