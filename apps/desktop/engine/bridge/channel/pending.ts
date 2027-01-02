// The requests under way, from the check before one is written to its answer or
// its expiry. Each is registered before its bytes go out, carries the next
// sequence of its lane, and is written once: one whose answer is lost is unknown
// and is never sent again.
import { randomUUID } from "node:crypto";
import { AliveQuestion } from "../process/alive.ts";
import {
  behindSaveMillis,
  frameCall,
  isPolling,
  pendingCall,
  remainingMillis,
  type Call,
  type Pending,
} from "../call.ts";
import { judgeAnswer } from "./correlation.ts";
import {
  BridgeError,
  ReadExpiredError,
  RequestNotSentError,
} from "../errors.ts";
import { ExpiredCalls } from "./expired.ts";
import { qualifyHandshake, startupCode } from "./handshake.ts";
import {
  laneOf,
  reservedRequestId,
  validCallBody,
  validCallDeadline,
  wireRequestId,
  type ReadLane,
} from "./lane.ts";
import type { ResponseCorrelation } from "../process/lifecycle.ts";
import { diagnosticExpired, diagnosticObservation } from "../observation.ts";
import {
  answeredInOrder,
  type Context,
  type Identity,
  type Outcome,
  type Response,
} from "../wire.ts";

// So many calls of one method are awaited at most that expired alone or still
// could. Another method has its own, so that one that is never answered cannot
// shut the others out.
const awaitedPerMethod = 16;

/** What the requests need of the connection they go over, read live. */
export type CallConnection = Readonly<{
  stopped(): boolean;
  context(): Context | undefined;
  pipeFull(): boolean;
  write(bytes: Buffer): void;
  fail(
    code: string,
    state?: "unknown" | "unavailable",
    correlation?: ResponseCorrelation,
  ): void;
  adopt(identity: Identity, context: Context): void;
  startReads(): void;
}>;

export class PendingCalls {
  private readonly pending = new Map<string, Pending>();
  private readonly expired = new ExpiredCalls();
  private readonly alive = new AliveQuestion(() =>
    this.send({
      method: "core.status",
      body: {},
      id: randomUUID(),
      timeoutMs: behindSaveMillis,
      kind: "question",
    }),
  );
  private hurried = 0;
  // Every wire request carries the next sequence of its lane under this
  // connection nonce: ordinary calls share one lane, each registered read-only
  // poll has its own. Constant state replaces a lifetime request history, so
  // the pipe has no request cap; the backend refuses replays and gaps.
  private readonly pollNonce = randomUUID();
  private requestSequence = 0n;
  private readonly polls = new Map<string, bigint>();
  // Restarts the time of a handshake under way; see reading.ts.
  private startMoved: (() => void) | undefined;

  constructor(private readonly connection: CallConnection) {}

  get size(): number {
    return this.pending.size;
  }

  send(call: Call): Promise<Outcome> {
    if (this.connection.stopped())
      return Promise.reject(
        new BridgeError("unavailable", "backend_unavailable"),
      );
    const lane = laneOf(call.method);
    const refusal = this.refusal(call, lane);
    if (refusal) return Promise.reject(refusal);
    const sequence =
      lane === undefined
        ? this.requestSequence + 1n
        : (this.polls.get(lane) ?? 0n) + 1n;
    if (sequence > 18446744073709551615n)
      return Promise.reject(new RequestNotSentError());
    const wireId = wireRequestId(lane, this.pollNonce, sequence);
    const framed = frameCall(call, wireId, this.connection.context());
    if (framed instanceof BridgeError) return Promise.reject(framed);
    // Framing consumes the original host budget. Refuse before write without
    // consuming the caller ID or stopping this Client when no time remains.
    const remainingMs = remainingMillis(call);
    if (!Number.isFinite(remainingMs) || remainingMs <= 0)
      return Promise.reject(
        new RequestNotSentError("request_deadline_expired"),
      );
    // Consumed only when the frame is submitted; local refusals above keep
    // the lane contiguous. A failed write stops this Client.
    if (lane === undefined) this.requestSequence = sequence;
    else this.polls.set(lane, sequence);
    const deadlineMillis = Date.now() + remainingMs;
    return new Promise((resolve, reject) => {
      const timer = this.startTimer(wireId, call, lane, remainingMs);
      this.pending.set(
        wireId,
        pendingCall(call, lane, deadlineMillis, { resolve, reject, timer }),
      );
      if (call.handshake) this.restartWhileReading(wireId, call);
      this.connection.write(framed);
    });
  }

  /** Takes the answer of a request under way, or of one that expired alone. */
  answer(response: Response): void {
    const context = this.connection.context();
    const crossed = (correlation: ResponseCorrelation): void =>
      this.connection.fail("crossed_response_context", "unknown", correlation);
    if (this.expired.take(response, context, crossed)) return;
    const wireId = response.id;
    const pending = wireId ? this.pending.get(wireId) : undefined;
    if (!wireId || !pending) {
      this.connection.fail("crossed_response_id");
      return;
    }
    const verdict = judgeAnswer(
      response,
      pending,
      context,
      this.pending.values(),
    );
    switch (verdict.is) {
      case "crossed":
        crossed(verdict.correlation);
        return;
      case "late":
        this.connection.fail("response_timeout");
        return;
      case "expired":
        this.settle(wireId, pending);
        pending.reject(diagnosticExpired(verdict.original));
        return;
      case "fault": {
        this.settle(wireId, pending);
        const code = pending.handshake
          ? startupCode(response.error?.code === -32001 ? verdict.code : "")
          : verdict.code;
        const unknown =
          pending.handshake &&
          (code === "PROFILE_CLEANUP_UNKNOWN" ||
            code === "STARTUP_UNCONFIRMED");
        pending.reject(new BridgeError(unknown ? "unknown" : "refused", code));
        if (pending.handshake) this.connection.fail("handshake_refused");
        return;
      }
      case "answer":
        this.accept(wireId, pending, verdict.result);
    }
  }

  /**
   * Until the returned release no effect waits past its own limit: for a Quit or an owner's Stop that waits behind it. One that already does is lost
   * at once, and the client with it.
   */
  hurry(): () => void {
    this.hurried += 1;
    if ([...this.pending.values()].some((item) => item.overdue))
      this.connection.fail("response_timeout");
    let held = true;
    return () => {
      if (held) this.hurried -= 1;
      held = false;
    };
  }

  /** The engine says that its start still reads. */
  startReading(): void {
    this.startMoved?.();
  }

  /** The handshake is over: what the engine says later restarts nothing. */
  startSettled(): void {
    this.startMoved = undefined;
  }

  /** The connection ended: every request under way ends with it. */
  end(state: "unknown" | "unavailable", code: string): void {
    for (const pending of this.pending.values()) {
      clearTimeout(pending.timer);
      clearImmediate(pending.timeoutCheck);
      pending.reject(new BridgeError(state, code));
    }
    this.pending.clear();
    this.expired.clear();
  }

  // Why the call may not even take a sequence.
  private refusal(
    call: Call,
    lane: ReadLane | undefined,
  ): BridgeError | undefined {
    const { id, method, body, operationId } = call;
    // The one question goes out even when nothing else may.
    if (
      call.kind !== "question" &&
      (this.connection.pipeFull() || this.noPlace(method, lane))
    )
      return new RequestNotSentError();
    if (reservedRequestId(id))
      return new BridgeError("refused", "reserved_request_id");
    // A caller ID correlates one live call; wire replay protection is the
    // sequence and effect fences are module operation IDs.
    if ([...this.pending.values()].some((item) => item.callerId === id))
      return new BridgeError("refused", "duplicate_request_id");
    if (!validCallDeadline(call.timeoutMs, call.deadlineAtMillis, method, body))
      return new BridgeError("refused", "invalid_deadline");
    const polling = isPolling(method);
    if (!validCallBody({ id, body, operationId, lane, polling }))
      return new BridgeError("refused", "invalid_request");
    return undefined;
  }

  // Pure observations have a separate bounded allowance. Keep all 32
  // original request slots available even while diagnostics await replies.
  // Active ordinary calls plus active/expired diagnostics total at most 64.
  private noPlace(method: string, lane: ReadLane | undefined): boolean {
    const underWay = [...this.pending.values()];
    const diagnostics = underWay.filter(
      (item) => item.healthObservation || item.observation,
    ).length;
    const awaited =
      this.expired.awaited(method) +
      underWay.filter(
        (item) => item.method === method && (item.late || item.kind === "read"),
      ).length;
    return (
      (lane === "health" || isPolling(method)
        ? this.expired.diagnosticCount + diagnostics >= 32
        : this.pending.size - diagnostics >= 32) || awaited >= awaitedPerMethod
    );
  }

  private startTimer(
    wireId: string,
    call: Call,
    lane: ReadLane | undefined,
    remainingMs: number,
  ): Pending["timer"] {
    return setTimeout(() => {
      // Reciprocal command polls retain their one-IO-turn empty-poll grace.
      // So do the question and the handshake: a stall of this process is no
      // silent engine.
      // Pure diagnostics expire independently, with bounded late-reply
      // correlation; they cannot poison unrelated work merely for lateness.
      if (
        lane === "browser" ||
        lane === "settings" ||
        call.kind === "question" ||
        call.handshake
      ) {
        const pending = this.pending.get(wireId);
        if (pending)
          pending.timeoutCheck = setImmediate(() => this.expire(wireId, call));
      } else this.expire(wireId, call);
    }, remainingMs);
  }

  // An engine whose start still reads is given the whole time again. What
  // it said while that time ran out is heard before the time counts.
  private restartWhileReading(wireId: string, call: Call): void {
    this.startMoved = () => {
      const pending = this.pending.get(wireId);
      if (!pending) return;
      clearTimeout(pending.timer);
      clearImmediate(pending.timeoutCheck);
      pending.timer = setTimeout(() => {
        pending.timeoutCheck = setImmediate(() => this.expire(wireId, call));
      }, call.movedMs);
      this.connection.startReads();
    };
  }

  private expire(wireId: string, call: Call): void {
    const pending = this.pending.get(wireId);
    if (!pending) return;
    if (
      call.kind === "final" &&
      call.deadlineAtMillis === undefined &&
      this.hurried === 0 &&
      answeredInOrder(call.method)
    ) {
      this.waitForQuestion(wireId, pending);
      return;
    }
    const diagnostic = diagnosticObservation(pending);
    this.pending.delete(wireId);
    if (pending.late || call.kind === "read") {
      this.expired.keep(wireId, pending);
      pending.reject(
        pending.late
          ? new ReadExpiredError()
          : new BridgeError("unknown", "response_timeout"),
      );
      void this.alive.answered();
      return;
    }
    if (diagnostic) {
      // This read timed out, not its shared backend. Retain bounded
      // metadata until the original reply, never resend or restore it.
      this.expired.keepDiagnostic(wireId, diagnostic);
      pending.reject(diagnosticExpired(diagnostic));
      return;
    }
    if (
      call.kind === "question" &&
      [...this.pending.values()].some((item) => item.kind === "final")
    ) {
      // That call may hold Go's reader. Its own expiry decides, and this
      // answer comes after its own.
      this.expired.keep(wireId, pending);
      pending.reject(new BridgeError("unknown", "response_timeout"));
      return;
    }
    pending.reject(new BridgeError("unknown", "response_timeout"));
    this.connection.fail("response_timeout");
  }

  // An effect past its limit that is answered in order: see call.ts.
  private waitForQuestion(wireId: string, pending: Pending): void {
    const lost = (): void => this.connection.fail("response_timeout");
    pending.overdue = true;
    pending.timer = setTimeout(() => {
      pending.timeoutCheck = setImmediate(lost);
    }, behindSaveMillis);
    void this.alive.untilSettled(() => this.pending.has(wireId), lost);
  }

  private accept(wireId: string, pending: Pending, result: Outcome): void {
    if (pending.handshake) {
      const qualified = qualifyHandshake(result, pending.handshake);
      if ("code" in qualified) {
        this.settle(wireId, pending);
        pending.reject(new BridgeError("refused", qualified.code));
        this.connection.fail(qualified.code);
        return;
      }
      // Adopt verified identity before the decoder handles the next frame.
      this.connection.adopt(qualified.identity, result.context);
    }
    this.settle(wireId, pending);
    // Validate the exact original wire reply above before translating the
    // private sequenced correlation back to its host caller.
    pending.resolve(
      result.requestId === pending.callerId
        ? result
        : { ...result, requestId: pending.callerId },
    );
  }

  private settle(wireId: string, pending: Pending): void {
    clearTimeout(pending.timer);
    clearImmediate(pending.timeoutCheck);
    this.pending.delete(wireId);
  }
}
