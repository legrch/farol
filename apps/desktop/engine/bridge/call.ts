// One request to the engine before it is written: what its loss costs, how long
// it may wait, the frame it becomes and what is kept of it until its answer.
// Nothing here is sent or remembered; pending.ts does both.
import { BridgeError } from "./errors.ts";
import { frame } from "./channel/frame.ts";
import {
  expiresAlone,
  expiresByItself,
  type ReadLane,
} from "./channel/lane.ts";
import type { HealthObservation, PollingObservation } from "./observation.ts";
import {
  validate,
  type ComputerConnectorHealthRequest,
  type ComputerConnectorPollingRequest,
  type Context,
  type Handshake,
  type Json,
  type Outcome,
  type Request,
} from "./wire.ts";

// What an expired call costs is decided here alone. A pure read (lane.ts), and
// any call whose caller takes a late answer, costs itself. The answer of every
// other call is final for somebody, so losing it ends the client. An engine is
// taken for silent only once it leaves the question after such an expiry
// unanswered too, and no final call that may still hold it is within its time.
//
// A final call is lost at its limit, except an effect that the wire names as
// answered in order. That one asks the question too and waits for it, for the
// answer of one that is merely slow comes first. Not while somebody hurries.
//
// Go reads one request after the other, so any request may wait behind a whole
// save. A read whose late answer nobody takes is given longer than a save is,
// whatever less its caller asked for. A final call is given that time on top of
// its own. An absolute host deadline still holds, and nothing waits past it.
export const behindSaveMillis = 15_000;
const longestCallMillis = 30_000;

// A final call is one whose loss ends the client. The question is the client's
// own: whether the engine answers at all. A plain call waits as long as asked.
export type CallKind = "plain" | "read" | "final" | "question";

export type Call = Readonly<{
  method: string;
  body: Json;
  // The caller's ID; the wire carries another one.
  id: string;
  kind: CallKind;
  timeoutMs: number;
  operationId?: string;
  // Trusted host budget only; never sent as transport or provider authority.
  deadlineAtMillis?: number;
  // Where the answer goes if it comes after the deadline.
  late?: (outcome: Outcome) => void;
  handshake?: Handshake;
  // The time an engine gets again each time its start says it reads.
  movedMs?: number;
}>;

export type Pending = {
  callerId: string;
  method: string;
  kind: CallKind;
  resolve: (outcome: Outcome) => void;
  reject: (error: BridgeError) => void;
  timer: ReturnType<typeof setTimeout>;
  timeoutCheck?: ReturnType<typeof setImmediate>;
  poll?: Readonly<{
    deadlineMillis: number;
    shape: "BrowserNextResult" | "SettingsDocumentState";
  }>;
  observation?: PollingObservation;
  healthObservation?: HealthObservation;
  // Past its limit, and kept for as long as a question may be out.
  overdue?: true;
  // Where the answer of a read goes if it comes after its deadline.
  late?: (outcome: Outcome) => void;
  operationId?: string;
  handshake?: Handshake;
};

export function kindOf(method: string, takesLateAnswer: boolean): CallKind {
  return expiresAlone(method)
    ? "read"
    : takesLateAnswer || expiresByItself(method)
      ? "plain"
      : "final";
}

export function isPolling(method: string): boolean {
  return method === "computer.connector.polling";
}

// Read after framing, which consumes the original host budget.
export function remainingMillis(call: Call): number {
  const { kind, late, timeoutMs, deadlineAtMillis } = call;
  const waitMs =
    kind === "read" && !late
      ? Math.max(timeoutMs, behindSaveMillis)
      : kind === "final"
        ? Math.min(timeoutMs + behindSaveMillis, longestCallMillis)
        : timeoutMs;
  return deadlineAtMillis === undefined
    ? waitMs
    : Math.min(waitMs, deadlineAtMillis - Date.now());
}

/** The bytes of the request, or why the wire does not take it. */
export function frameCall(
  call: Call,
  wireId: string,
  context: Context | undefined,
): Buffer | BridgeError {
  const { method, body, operationId } = call;
  const params = {
    body,
    ...(context ? { context } : {}),
    ...(operationId !== undefined ? { operationId } : {}),
  };
  const request: Request = { jsonrpc: "2.0", id: wireId, method, params };
  if (!validate("Request", request))
    return new BridgeError("refused", "invalid_request");
  try {
    return frame(request);
  } catch {
    return new BridgeError("refused", "oversized_request");
  }
}

/**
 * What the answer is held against. What a diagnostic asked for is copied, so
 * that its caller cannot change it meanwhile.
 */
export function pendingCall(
  call: Call,
  lane: ReadLane | undefined,
  deadlineMillis: number,
  settle: Pick<Pending, "resolve" | "reject" | "timer">,
): Pending {
  const { id, method, kind, body, operationId, late, handshake } = call;
  return {
    callerId: id,
    method,
    kind,
    ...settle,
    ...(lane !== "browser" && lane !== "settings"
      ? {}
      : {
          poll: {
            deadlineMillis,
            shape:
              lane === "browser"
                ? ("BrowserNextResult" as const)
                : ("SettingsDocumentState" as const),
          },
        }),
    ...(isPolling(method)
      ? {
          observation: pollingAsked(
            body as unknown as ComputerConnectorPollingRequest,
            deadlineMillis,
          ),
        }
      : {}),
    ...(lane === "health"
      ? {
          healthObservation: healthAsked(
            body as unknown as ComputerConnectorHealthRequest,
            deadlineMillis,
          ),
        }
      : {}),
    ...(operationId !== undefined ? { operationId } : {}),
    ...(late ? { late } : {}),
    ...(handshake ? { handshake } : {}),
  };
}

function pollingAsked(
  body: ComputerConnectorPollingRequest,
  deadlineMillis: number,
): PollingObservation {
  return {
    deadlineMillis,
    binding: Object.freeze({ ...body.binding }),
    samples: Object.freeze({ ...body.samples }),
  };
}

function healthAsked(
  body: ComputerConnectorHealthRequest,
  deadlineMillis: number,
): HealthObservation {
  return {
    deadlineMillis,
    binding: Object.freeze({ ...body.binding }),
    expectedInstanceId: body.expectedInstanceId,
    ...(body.snapshot
      ? { sampleAtMillis: body.snapshot.snapshotAtMillis }
      : {}),
  };
}
