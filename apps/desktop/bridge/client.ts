import { normalizeNativeRefusalResponse } from "../renderer/native-refusal";
import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { randomUUID } from "node:crypto";
import { isAbsolute } from "node:path";
import type { Writable } from "node:stream";
import {
  BridgeError,
  RequestNotSentError,
  ReadExpiredError,
} from "./errors.ts";
import { Decoder, frame } from "./frame.ts";
import {
  diagnosticExpired,
  diagnosticObservation,
  matchesDiagnostic,
  type DiagnosticObservation,
  type HealthObservation,
  type PollingObservation,
} from "./observation.ts";
import {
  activityOf,
  lifecycleCode,
  lifecycleIdentity,
  lifecycleObservation,
  type BackendLifecycleCode,
  type BackendLifecycleObservation,
  type ChildTerminalObservation,
  type LifecycleIdentity,
  type ResponseCorrelation,
} from "./lifecycle.ts";
import {
  expiresAlone,
  expiresByItself,
  laneOf,
  reservedRequestId,
  validCallBody,
  validCallDeadline,
  wireRequestId,
} from "./lane.ts";
import { StartAbandoned, unlessAbandoned } from "./abandon.ts";
import { qualifyHandshake } from "./handshake.ts";
import { watchReading } from "./reading.ts";
import { createSequencer } from "./sequence.ts";
import {
  copyNativeCodexReadLaunch,
  copyShellMetadata,
  nativeArguments,
  refuseInvalidNative,
  refuseInvalidStartup,
  startupArguments,
  writeShellMetadata,
  type NativeCoreLaunch,
} from "./launch.ts";
import {
  answeredInOrder,
  protocolMajor,
  protocolMinor,
  validate,
  type Context,
  type ComputerConnectorHealthRequest,
  type ComputerConnectorPollingRequest,
  type EventData,
  type Handshake,
  type Identity,
  type Json,
  type Outcome,
  type Request,
  type Response,
} from "./wire.ts";

export {
  BridgeError,
  HealthObservationExpiredError,
  PollingObservationExpiredError,
  ReadExpiredError,
  RequestNotSentError,
} from "./errors.ts";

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
// So many calls of one method are awaited at most that expired alone or still
// could. Another method has its own, so that one that is never answered cannot
// shut the others out.
const awaitedPerMethod = 16;
// How long an owned child has to end by itself once its input is closed, and by
// when its end must have been seen.
const exitMillis = 5_000;
export const exitSeenMillis = 6_000;

// A final call is one whose loss ends the client. The question is the client's
// own: whether the engine answers at all. A plain call waits as long as asked.
type CallKind = "plain" | "read" | "final" | "question";

type Pending = {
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

/**
 * How a child of this client ended: in which phase the client was lost, and the
 * exit that was seen. `unobserved` says only that none was seen in time.
 */
export type ClientEnd = Readonly<{
  phase: BackendLifecycleObservation["phase"];
  terminal: ChildTerminalObservation | "unobserved";
}>;

export {
  copyNativeCodexReadLaunch,
  type NativeCodexReadSelection,
  type NativeCoreLaunch,
} from "./launch.ts";
export type {
  BackendLifecycleObservation,
  ChildTerminalObservation,
} from "./lifecycle.ts";

// Trusted Electron host only. No renderer IPC, endpoint discovery or automatic restart.
export class Client {
  private decoder = new Decoder();
  private pending = new Map<string, Pending>();
  // Never evict unresolved diagnostic IDs: a late original reply must retain
  // its correlation. At capacity only new diagnostics backpressure; ordinary
  // requests stay independent.
  private expiredDiagnostics = new Map<string, DiagnosticObservation>();
  // Calls that expired alone and are still awaited, so that a late answer is
  // known for what it is. At capacity only new ones backpressure.
  private expiredCalls = new Map<
    string,
    Readonly<{
      method: string;
      callerId: string;
      operationId?: string | undefined;
      late?: ((outcome: Outcome) => void) | undefined;
    }>
  >();
  private asking: Promise<boolean> | undefined;
  private hurried = 0;
  // Every wire request carries the next sequence of its lane under this
  // connection nonce: ordinary calls share one lane, each registered read-only
  // poll has its own. Constant state replaces a lifetime request history, so
  // the pipe has no request cap; the backend refuses replays and gaps.
  private readonly pollNonce = randomUUID();
  private requestSequence = 0n;
  private readonly polls = new Map<string, bigint>();
  private stopped = false;
  private context: Context | undefined;
  private identity: Identity | undefined;
  private connecting = false;
  private readonly sequencer = createSequencer();
  private listeners = new Set<(event: EventData, stale: boolean) => void>();
  private diagnosticBytes = 0;
  // Restarts the time of a handshake under way; see reading.ts.
  private startMoved: (() => void) | undefined;
  private writerBusy = false;
  private childClosed = false;
  private terminal: ChildTerminalObservation | undefined;
  private endPhase: ClientEnd["phase"] = "startup";
  private endLimit: ReturnType<typeof setTimeout> | undefined;
  private end: ClientEnd | undefined;
  private readonly endListeners = new Set<(end: ClientEnd) => void>();
  private lost = false;
  private readonly lossListeners = new Set<() => void>();
  private terminalObservation: Promise<ChildTerminalObservation> | undefined;
  private forcedTermination = false;
  private detachStreams: (() => void)[] = [];
  private onDrain = (): void => {
    this.writerBusy = false;
  };
  private cleanupPromise: Promise<void> | undefined;
  private resourceReleased = false;
  private resourceError: BridgeError | undefined;
  private cleanup: "none" | "pending" | "confirmed" | "unknown" = "none";
  private closeRequested = false;
  private readonly lifecycle = new Map<
    BackendLifecycleObservation["event"],
    BackendLifecycleObservation
  >();
  private readonly lifecycleIdentity: LifecycleIdentity | undefined;
  constructor(
    private child: ChildProcessWithoutNullStreams,
    private owned = false,
    private releaseResource?: () => void,
    private readonly onLifecycleObservation?: (
      observation: BackendLifecycleObservation,
    ) => void,
    identity?: Readonly<{
      hostLifetimeId: string;
      childLaunchId: string;
    }>,
    // Told each time the engine says that its start still reads.
    private readonly onStartReading?: () => void,
  ) {
    this.lifecycleIdentity = lifecycleIdentity(identity);
    const reading = watchReading(() => this.startMoved?.());
    const onData = (data: Buffer): void => {
      try {
        this.decoder.push(data, (value) => this.receive(value));
      } catch {
        this.fail("protocol_violation");
      }
    };
    const onEnd = (): void => {
      try {
        this.decoder.finish();
        this.fail("transport_ended");
      } catch {
        this.fail("truncated_frame");
      }
    };
    const onStreamError = (): void => this.fail("transport_failed");
    const onDiagnostic = (data: Buffer): void => {
      this.diagnosticBytes = Math.min(
        65536,
        this.diagnosticBytes + data.length,
      );
      reading(data);
    };
    const onError = (): void =>
      this.fail(
        "backend_unavailable",
        child.pid === undefined ? "unavailable" : "unknown",
      );
    const onClose = (
      exitCode: number | null,
      signal: NodeJS.Signals | null,
    ): void => {
      this.terminal = Object.freeze({
        exitCode,
        signal,
        forced: this.forcedTermination,
      });
      this.childClosed = true;
      this.observeLifecycle(
        "child-close",
        this.closeRequested &&
          exitCode === 0 &&
          signal === null &&
          !this.forcedTermination
          ? "backend_requested_clean_exit"
          : "backend_child_closed",
        "observed",
        exitCode,
        signal,
      );
      this.fail("backend_unavailable");
      clearTimeout(this.endLimit);
      // Told as seen only once what this launch held is let go, also where the
      // cleanup had given up before the exit came.
      const { terminal } = this;
      const tell = (): void => {
        this.releaseOnce();
        if (!this.resourceError) this.tellEnd(terminal);
        else if (!this.end) this.tellEnd("unobserved");
      };
      void this.cleanupOwned().then(tell, tell);
    };
    child.stdout.on("data", onData);
    child.stdout.on("end", onEnd);
    child.stdout.on("error", onStreamError);
    child.stdin.on("error", onStreamError);
    child.stderr.on("data", onDiagnostic);
    child.once("error", onError);
    child.once("close", onClose);
    this.detachStreams = [
      () => {
        child.stdout.off("data", onData);
      },
      () => {
        child.stdout.off("end", onEnd);
      },
      () => {
        child.stdout.off("error", onStreamError);
      },
      () => {
        child.stdin.off("error", onStreamError);
      },
      () => {
        child.stdin.off("drain", this.onDrain);
      },
      () => {
        child.stderr.off("data", onDiagnostic);
      },
      () => {
        child.off("error", onError);
      },
      () => {
        child.off("close", onClose);
      },
    ];
  }
  // movedMs is the time an engine gets again each time its start says it reads.
  async handshake(
    expected: Handshake,
    timeoutMs: number,
    movedMs = timeoutMs,
  ): Promise<Identity> {
    if (this.context || this.identity || this.connecting)
      throw new BridgeError("refused", "already_connected");
    if (!validate("Handshake", expected))
      throw new BridgeError("refused", "invalid_handshake");
    const hello = Object.freeze({ ...expected });
    this.connecting = true;
    try {
      await this.send(
        "core.handshake",
        hello as unknown as Json,
        randomUUID(),
        timeoutMs,
        { handshake: hello, movedMs },
      );
      if (this.stopped || !this.identity)
        throw new BridgeError("unknown", "backend_unavailable");
      return this.identity;
    } finally {
      this.connecting = false;
      this.startMoved = undefined;
    }
  }

  // Trusted host composition consumes the already validated handshake context.
  // This never issues another handshake or derives identity from caller input.
  get verifiedContext(): Readonly<Context> {
    if (this.stopped)
      throw new BridgeError("unavailable", "backend_unavailable");
    if (!this.context)
      throw new BridgeError("unavailable", "handshake_required");
    return this.context;
  }

  // Original validated handshake facts, never a request, renewed handshake,
  // effect probe or authority grant. The retained array is frozen on adoption.
  get verifiedCapabilities(): readonly string[] {
    void this.verifiedContext;
    if (!this.identity)
      throw new BridgeError("unavailable", "handshake_required");
    return this.identity.capabilities;
  }

  request(
    method: string,
    body: Json,
    options: {
      id?: string;
      operationId?: string;
      timeoutMs?: number;
      // Trusted host budget only; never sent as transport or provider authority.
      deadlineAtMillis?: number;
      // For a call that may take long: its expiry ends this call only, and a
      // later answer goes here.
      late?: (outcome: Outcome) => void;
    } = {},
  ): Promise<Outcome> {
    if (!this.context)
      return Promise.reject(
        new BridgeError("unavailable", "handshake_required"),
      );
    return this.send(
      method,
      body,
      options.id ?? randomUUID(),
      options.timeoutMs ?? 2000,
      {
        ...options,
        kind: expiresAlone(method)
          ? "read"
          : options.late || expiresByItself(method)
            ? "plain"
            : "final",
      },
    );
  }
  subscribe(listener: (event: EventData, stale: boolean) => void): () => void {
    if (this.listeners.size >= 32)
      throw new BridgeError("unavailable", "observer_budget");
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }
  /**
   * Tells in the same tick that a connected backend is gone although nobody
   * asked for its end, which `onEnded` may tell only seconds later. A loss that
   * came before is told to a new listener at once.
   */
  onLost(listener: () => void): () => void {
    this.lossListeners.add(listener);
    if (this.lost) this.hear(listener);
    return () => {
      this.lossListeners.delete(listener);
    };
  }
  /**
   * Tells how the child ended. A child whose exit is not seen in time is told
   * as unobserved, and once more if its exit is seen after all. An end that was
   * told already is told to a new listener at once.
   */
  onEnded(listener: (end: ClientEnd) => void): () => void {
    this.endListeners.add(listener);
    const { end } = this;
    if (end) this.hear(() => listener(end));
    return () => {
      this.endListeners.delete(listener);
    };
  }
  /** Whether `onEnded` told an exit that was seen. */
  get ended(): boolean {
    return this.end !== undefined && this.end.terminal !== "unobserved";
  }
  private tellEnd(terminal: ClientEnd["terminal"]): void {
    const end = Object.freeze({ phase: this.endPhase, terminal });
    this.end = end;
    for (const listener of this.endListeners) this.hear(() => listener(end));
  }
  private hear(tell: () => void): void {
    try {
      tell();
    } catch {
      // A listener cannot change what ended.
    }
  }
  get cleanupState(): "none" | "pending" | "confirmed" | "unknown" {
    return this.cleanup;
  }
  get diagnosticByteCount(): number {
    return this.diagnosticBytes;
  }
  get lifecycleObservations(): readonly BackendLifecycleObservation[] {
    return Object.freeze([...this.lifecycle.values()]);
  }
  private get phase(): ClientEnd["phase"] {
    return this.closeRequested
      ? "closing"
      : this.context
        ? "active"
        : "startup";
  }
  private observeLifecycle(
    event: BackendLifecycleObservation["event"],
    code: BackendLifecycleCode,
    state: BackendLifecycleObservation["state"],
    exitCode: unknown = null,
    signal: unknown = null,
    correlation?: ResponseCorrelation,
  ): void {
    if (this.lifecycle.has(event)) return;
    const observation = lifecycleObservation({
      event,
      code,
      state,
      phase: this.phase,
      exitCode,
      signal,
      forced: this.forcedTermination,
      identity: this.lifecycleIdentity,
      ...(correlation ? { correlation } : {}),
    });
    this.lifecycle.set(event, observation);
    try {
      void Promise.resolve(this.onLifecycleObservation?.(observation)).catch(
        () => undefined,
      );
    } catch {
      // Diagnostics cannot alter original cleanup, admission or UNKNOWN.
    }
  }
  private send(
    method: string,
    body: Json,
    id: string,
    timeoutMs: number,
    {
      operationId,
      handshake,
      movedMs,
      deadlineAtMillis,
      late,
      kind = "plain",
    }: Readonly<{
      operationId?: string;
      handshake?: Handshake;
      movedMs?: number;
      deadlineAtMillis?: number;
      late?: (outcome: Outcome) => void;
      kind?: CallKind;
    }>,
  ): Promise<Outcome> {
    if (this.stopped)
      return Promise.reject(
        new BridgeError("unavailable", "backend_unavailable"),
      );
    const readLane = laneOf(method);
    const pollingObservation = method === "computer.connector.polling";
    const pendingDiagnostics = [...this.pending.values()].filter(
      (item) => item.healthObservation || item.observation,
    ).length;
    // Pure observations have a separate bounded allowance. Keep all 32
    // original request slots available even while diagnostics await replies.
    // Active ordinary calls plus active/expired diagnostics total at most 64.
    // The one question goes out even when nothing else may.
    const awaited =
      [...this.expiredCalls.values()].filter((item) => item.method === method)
        .length +
      [...this.pending.values()].filter(
        (item) => item.method === method && (item.late || item.kind === "read"),
      ).length;
    if (
      kind !== "question" &&
      (this.writerBusy ||
        (readLane === "health" || pollingObservation
          ? this.expiredDiagnostics.size + pendingDiagnostics >= 32
          : this.pending.size - pendingDiagnostics >= 32) ||
        awaited >= awaitedPerMethod)
    )
      return Promise.reject(new RequestNotSentError());
    if (reservedRequestId(id))
      return Promise.reject(new BridgeError("refused", "reserved_request_id"));
    // A caller ID correlates one live call; wire replay protection is the
    // sequence and effect fences are module operation IDs.
    if ([...this.pending.values()].some((item) => item.callerId === id))
      return Promise.reject(new BridgeError("refused", "duplicate_request_id"));
    if (!validCallDeadline(timeoutMs, deadlineAtMillis))
      return Promise.reject(new BridgeError("refused", "invalid_deadline"));
    if (
      !validCallBody({
        id,
        body,
        operationId,
        lane: readLane,
        polling: pollingObservation,
      })
    )
      return Promise.reject(new BridgeError("refused", "invalid_request"));
    const params = {
      body,
      ...(this.context ? { context: this.context } : {}),
      ...(operationId !== undefined ? { operationId } : {}),
    };
    const sequence =
      readLane === undefined
        ? this.requestSequence + 1n
        : (this.polls.get(readLane) ?? 0n) + 1n;
    if (sequence > 18446744073709551615n)
      return Promise.reject(new RequestNotSentError());
    const wireId = wireRequestId(readLane, this.pollNonce, sequence);
    const request: Request = { jsonrpc: "2.0", id: wireId, method, params };
    if (!validate("Request", request))
      return Promise.reject(new BridgeError("refused", "invalid_request"));
    let bytes: Buffer;
    try {
      bytes = frame(request);
    } catch {
      return Promise.reject(new BridgeError("refused", "oversized_request"));
    }
    const waitMs =
      kind === "read" && !late
        ? Math.max(timeoutMs, behindSaveMillis)
        : kind === "final"
          ? Math.min(timeoutMs + behindSaveMillis, longestCallMillis)
          : timeoutMs;
    // Framing consumes the original host budget. Refuse before write without
    // consuming the caller ID or stopping this Client when no time remains.
    const remainingMs =
      deadlineAtMillis === undefined
        ? waitMs
        : Math.min(waitMs, deadlineAtMillis - Date.now());
    if (!Number.isFinite(remainingMs) || remainingMs <= 0)
      return Promise.reject(
        new RequestNotSentError("request_deadline_expired"),
      );
    // Consumed only when the frame is submitted; local refusals above keep
    // the lane contiguous. A failed write stops this Client.
    if (readLane === undefined) this.requestSequence = sequence;
    else this.polls.set(readLane, sequence);
    const responseDeadline = Date.now() + remainingMs;
    const healthRequest =
      readLane === "health"
        ? (body as unknown as ComputerConnectorHealthRequest)
        : undefined;
    return new Promise((resolve, reject) => {
      const expire = () => {
        const pending = this.pending.get(wireId);
        if (!pending) return;
        if (
          kind === "final" &&
          deadlineAtMillis === undefined &&
          this.hurried === 0 &&
          answeredInOrder(method)
        ) {
          pending.overdue = true;
          pending.timer = setTimeout(() => {
            pending.timeoutCheck = setImmediate(() =>
              this.fail("response_timeout"),
            );
          }, behindSaveMillis);
          void this.askUntilSettled(wireId);
          return;
        }
        const diagnostic = diagnosticObservation(pending);
        this.pending.delete(wireId);
        const remember = () =>
          this.expiredCalls.set(wireId, {
            method,
            callerId: pending.callerId,
            operationId: pending.operationId,
            late: pending.late,
          });
        if (pending.late || kind === "read") {
          remember();
          pending.reject(
            pending.late
              ? new ReadExpiredError()
              : new BridgeError("unknown", "response_timeout"),
          );
          void this.askWhetherAlive();
          return;
        }
        if (diagnostic) {
          // This read timed out, not its shared backend. Retain bounded
          // metadata until the original reply, never resend or restore it.
          this.expiredDiagnostics.set(wireId, diagnostic);
          pending.reject(diagnosticExpired(diagnostic));
          return;
        }
        if (
          kind === "question" &&
          [...this.pending.values()].some((item) => item.kind === "final")
        ) {
          // That call may hold Go's reader. Its own expiry decides, and this
          // answer comes after its own.
          remember();
          pending.reject(new BridgeError("unknown", "response_timeout"));
          return;
        }
        reject(new BridgeError("unknown", "response_timeout"));
        this.fail("response_timeout");
      };
      const timer = setTimeout(() => {
        // Reciprocal command polls retain their one-IO-turn empty-poll grace.
        // So do the question and the handshake: a stall of this process is no
        // silent engine.
        // Pure diagnostics expire independently, with bounded late-reply
        // correlation; they cannot poison unrelated work merely for lateness.
        if (
          readLane === "browser" ||
          readLane === "settings" ||
          kind === "question" ||
          handshake
        ) {
          const pending = this.pending.get(wireId);
          if (pending) pending.timeoutCheck = setImmediate(expire);
        } else expire();
      }, remainingMs);
      this.pending.set(wireId, {
        callerId: id,
        method,
        kind,
        resolve,
        reject,
        timer,
        ...(readLane !== "browser" && readLane !== "settings"
          ? {}
          : {
              poll: {
                deadlineMillis: responseDeadline,
                shape:
                  readLane === "browser"
                    ? ("BrowserNextResult" as const)
                    : ("SettingsDocumentState" as const),
              },
            }),
        ...(pollingObservation
          ? {
              observation: {
                deadlineMillis: responseDeadline,
                binding: Object.freeze({
                  ...(body as unknown as ComputerConnectorPollingRequest)
                    .binding,
                }),
                samples: Object.freeze({
                  ...(body as unknown as ComputerConnectorPollingRequest)
                    .samples,
                }),
              },
            }
          : {}),
        ...(healthRequest
          ? {
              healthObservation: {
                deadlineMillis: responseDeadline,
                binding: Object.freeze({ ...healthRequest.binding }),
                expectedInstanceId: healthRequest.expectedInstanceId,
                ...(healthRequest.snapshot
                  ? { sampleAtMillis: healthRequest.snapshot.snapshotAtMillis }
                  : {}),
              },
            }
          : {}),
        ...(operationId !== undefined ? { operationId } : {}),
        ...(late ? { late } : {}),
        ...(handshake ? { handshake } : {}),
      });
      // An engine whose start still reads is given the whole time again. What
      // it said while that time ran out is heard before the time counts.
      if (handshake)
        this.startMoved = () => {
          const pending = this.pending.get(wireId);
          if (!pending) return;
          clearTimeout(pending.timer);
          clearImmediate(pending.timeoutCheck);
          pending.timer = setTimeout(() => {
            pending.timeoutCheck = setImmediate(expire);
          }, movedMs);
          this.onStartReading?.();
        };
      try {
        if (!this.child.stdin.write(bytes)) {
          this.writerBusy = true;
          this.child.stdin.once("drain", this.onDrain);
        }
      } catch {
        this.fail("transport_failed");
      }
    });
  }
  /**
   * Until the returned release no effect waits past its own limit: for a Quit, an
   * update or an owner's Stop that waits behind it. One that already does is lost
   * at once, and the client with it.
   */
  hurry(): () => void {
    this.hurried += 1;
    if ([...this.pending.values()].some((item) => item.overdue))
      this.fail("response_timeout");
    let held = true;
    return () => {
      if (held) this.hurried -= 1;
      held = false;
    };
  }
  // A call that expired met a slow engine or a silent one. One bounded question
  // at a time tells which: any answer keeps the client. None ends it, unless a
  // final call is still within its time. One that is still out was sent after any
  // final call that expires meanwhile, since that one has waited longer than a
  // question may. Says whether there was an answer.
  private askWhetherAlive(): Promise<boolean> {
    const settled = (answered: boolean): boolean => {
      this.asking = undefined;
      return answered;
    };
    return (this.asking ??= this.send(
      "core.status",
      {},
      randomUUID(),
      behindSaveMillis,
      { kind: "question" },
    ).then(
      () => settled(true),
      (error: BridgeError) => settled(error.code !== "response_timeout"),
    ));
  }
  // An answer that leaves the effect before it open is the end. The question may
  // be one that was out already and ends sooner than the time of this effect:
  // then another one is asked, and that time, its own timer, is the end.
  private async askUntilSettled(wireId: string): Promise<void> {
    while (this.pending.has(wireId))
      if (await this.askWhetherAlive())
        if (this.pending.has(wireId)) this.fail("response_timeout");
  }
  private mismatch(
    result: Outcome,
    id: Response["id"],
    operationId?: string,
  ): ResponseCorrelation["mismatch"] | undefined {
    if (result.requestId !== id) return "request";
    if (result.operationId !== operationId) return "operation";
    if (this.context) {
      if (result.context.profileId !== this.context.profileId) return "profile";
      if (result.context.backendGeneration !== this.context.backendGeneration)
        return "generation";
    }
    return undefined;
  }
  // Only another call still pending at receipt can be recognized here.
  // Never preserve the identities of calls that have already ended.
  private operationDifference(
    pending: Pending,
    received: string | undefined,
  ): NonNullable<ResponseCorrelation["operation"]> {
    if (received === undefined) return "missing";
    for (const other of this.pending.values()) {
      if (other !== pending && other.operationId === received)
        return "other-pending";
    }
    return pending.operationId === undefined ? "unexpected" : "different";
  }
  private receive(value: unknown): void {
    if (this.stopped) return;
    if (validate("Event", value)) {
      const event = (value as { params: EventData }).params;
      const admission = this.sequencer.admit(event, this.context);
      if (!admission.admitted) {
        this.fail(admission.code);
        return;
      }
      for (const listener of this.listeners) {
        try {
          listener(event, admission.stale);
        } catch {
          // A local observer failure cannot invalidate wire data or pending work.
          this.listeners.delete(listener);
        }
      }
      return;
    }
    normalizeNativeRefusalResponse(value);
    if (!validate("Response", value)) {
      this.fail("invalid_response");
      return;
    }
    const response = value as Response;
    const overdue = response.id
      ? this.expiredCalls.get(response.id)
      : undefined;
    if (overdue) {
      const result = response.result;
      const mismatch = result
        ? this.mismatch(result, response.id, overdue.operationId)
        : "fault";
      if (!result || mismatch) {
        this.fail("crossed_response_context", "unknown", {
          lane: "expired-call",
          mismatch: mismatch ?? "fault",
        });
        return;
      }
      this.expiredCalls.delete(response.id!);
      try {
        overdue.late?.({ ...result, requestId: overdue.callerId });
      } catch {
        // The receiver cannot invalidate the pipe.
      }
      return;
    }
    const expired = response.id
      ? this.expiredDiagnostics.get(response.id)
      : undefined;
    if (expired) {
      const result = response.result;
      const mismatch = result ? this.mismatch(result, response.id) : "fault";
      if (!result || mismatch || !matchesDiagnostic(result, expired)) {
        this.fail("crossed_response_context", "unknown", {
          lane:
            expired.kind === "health" ? "expired-health" : "expired-polling",
          mismatch: mismatch ?? "diagnostic",
        });
        return;
      }
      this.expiredDiagnostics.delete(response.id!);
      return;
    }
    if (!response.id || !this.pending.has(response.id)) {
      this.fail("crossed_response_id");
      return;
    }
    const pending = this.pending.get(response.id);
    if (!pending) return;
    // A poll with a receiver for its late answer hands out no command: what comes
    // before its expiry ran is still its answer, whatever it says.
    const latePoll =
      pending.poll !== undefined &&
      pending.late === undefined &&
      (pending.timeoutCheck !== undefined ||
        Date.now() >= pending.poll.deadlineMillis);
    const lateObservation =
      pending.observation !== undefined &&
      (pending.timeoutCheck !== undefined ||
        Date.now() >= pending.observation.deadlineMillis);
    const lateHealthObservation =
      pending.healthObservation !== undefined &&
      (pending.timeoutCheck !== undefined ||
        Date.now() >= pending.healthObservation.deadlineMillis);
    if (response.result) {
      const result = response.result;
      const mismatch = this.mismatch(result, response.id, pending.operationId);
      if (mismatch) {
        this.fail("crossed_response_context", "unknown", {
          lane: "pending",
          mismatch,
          ...(mismatch === "operation"
            ? {
                activity: activityOf(pending.method),
                operation: this.operationDifference(
                  pending,
                  result.operationId,
                ),
              }
            : {}),
        });
        return;
      }
      if (
        pending.poll &&
        latePoll &&
        !(
          result.status === "ok" &&
          validate(pending.poll.shape, result.data) &&
          (result.data as { command?: unknown }).command === undefined
        )
      ) {
        // Observation of an empty original poll grants no effect authority.
        // A late command is refused here even if its own budget is still live.
        this.fail("response_timeout");
        return;
      }
      if (lateObservation || lateHealthObservation) {
        const original = diagnosticObservation(pending);
        if (!original || !matchesDiagnostic(result, original)) {
          this.fail("response_timeout");
          return;
        }
        clearTimeout(pending.timer);
        clearImmediate(pending.timeoutCheck);
        this.pending.delete(response.id);
        pending.reject(diagnosticExpired(original));
        return;
      }
      if (pending.handshake) {
        const qualified = qualifyHandshake(result, pending.handshake);
        const code = "code" in qualified ? qualified.code : undefined;
        if ("identity" in qualified) {
          // Adopt verified identity before the decoder handles the next frame.
          const identity = qualified.identity;
          Object.freeze(identity.capabilities);
          this.identity = Object.freeze(identity);
          this.context = Object.freeze({ ...result.context });
        }
        if (code) {
          clearTimeout(pending.timer);
          clearImmediate(pending.timeoutCheck);
          this.pending.delete(response.id);
          pending.reject(new BridgeError("refused", code));
          this.fail(code);
          return;
        }
      }
      clearTimeout(pending.timer);
      clearImmediate(pending.timeoutCheck);
      this.pending.delete(response.id);
      // Validate the exact original wire reply above before translating the
      // private sequenced correlation back to its host caller.
      pending.resolve(
        result.requestId === pending.callerId
          ? result
          : { ...result, requestId: pending.callerId },
      );
    } else {
      if (latePoll || lateObservation || lateHealthObservation) {
        this.fail("response_timeout");
        return;
      }
      clearTimeout(pending.timer);
      clearImmediate(pending.timeoutCheck);
      this.pending.delete(response.id);
      pending.reject(
        new BridgeError(
          "refused",
          response.error?.message ?? "protocol_refused",
        ),
      );
      if (pending.handshake) this.fail("handshake_refused");
    }
  }
  private fail(
    code: string,
    state: "unknown" | "unavailable" = "unknown",
    correlation?: ResponseCorrelation,
  ): void {
    if (this.stopped) return;
    this.stopped = true;
    this.endPhase = this.phase;
    if (this.endPhase === "active") {
      this.lost = true;
      for (const listener of this.lossListeners) this.hear(listener);
    }
    // Closing a quiet transport is not an operation with an unknown result.
    // Outstanding requests, unexpected failures and unconfirmed child cleanup
    // retain their original UNKNOWN evidence; terminal observation is separate.
    if (!(
      this.closeRequested &&
      code === "client_closed" &&
      this.pending.size === 0
    )) {
      this.observeLifecycle(
        "failure",
        lifecycleCode(code),
        state === "unavailable" ? "unavailable" : "outcome_unknown",
        null,
        null,
        correlation,
      );
    }
    for (const pending of this.pending.values()) {
      clearTimeout(pending.timer);
      clearImmediate(pending.timeoutCheck);
      pending.reject(new BridgeError(state, code));
    }
    this.pending.clear();
    this.expiredDiagnostics.clear();
    this.expiredCalls.clear();
    if (!this.owned) {
      for (const detach of this.detachStreams) detach();
      this.detachStreams = [];
      this.listeners.clear();
    }
    // Admission cannot recover this pipe. Cleanup never resubmits work or proves
    // cancellation of a module-owned OS/provider operation.
    void this.cleanupOwned().catch(() => {
      /* close() exposes unconfirmed cleanup. */
    });
    // Set here and not in the cleanup, which takes an exit code for an end.
    if (this.owned && !this.childClosed) {
      this.endLimit = setTimeout(
        () => this.tellEnd("unobserved"),
        exitSeenMillis,
      );
      this.endLimit.unref();
    }
  }
  private terminateOwned(): Promise<void> {
    if (!this.owned) return Promise.resolve();
    if (this.cleanupPromise) return this.cleanupPromise;
    if (
      this.childClosed ||
      this.child.exitCode !== null ||
      this.child.signalCode !== null
    ) {
      this.cleanup = "confirmed";
      this.child.stdin.destroy();
      this.child.stdout.destroy();
      this.child.stderr.destroy();
      return Promise.resolve();
    }
    this.cleanup = "pending";
    this.cleanupPromise = new Promise<void>((resolve, reject) => {
      const kill = setTimeout(() => {
        this.forcedTermination = true;
        this.child.kill("SIGKILL");
      }, exitMillis);
      const deadline = setTimeout(() => {
        clearTimeout(kill);
        this.cleanup = "unknown";
        this.observeLifecycle(
          "cleanup-unknown",
          "backend_cleanup_unconfirmed",
          "outcome_unknown",
        );
        reject(new BridgeError("unknown", "backend_cleanup_unconfirmed"));
      }, exitSeenMillis);
      this.child.once("close", () => {
        clearTimeout(kill);
        clearTimeout(deadline);
        this.cleanup = "confirmed";
        resolve();
      });
      this.child.stdin.end();
    });
    return this.cleanupPromise;
  }
  private async cleanupOwned(): Promise<void> {
    await this.terminateOwned();
    // Retain the profile if exact child termination is unknown. Closing these
    // descriptors is not a clean-retirement or successor-admission proof.
    if (this.cleanup === "confirmed") this.releaseOnce();
    if (this.resourceError) throw this.resourceError;
  }
  private releaseOnce(): void {
    if (!this.owned || this.resourceReleased) return;
    this.resourceReleased = true;
    try {
      this.releaseResource?.();
    } catch {
      this.resourceError = new BridgeError(
        "unknown",
        "profile_cleanup_unconfirmed",
      );
    }
  }
  /**
   * Ends an engine that is still starting and sees it leave. Nothing was asked
   * of it, and what its start wrote the next one finishes or removes, as after
   * any kill: true when the signal ended it, or it had left cleanly. One that
   * had failed by itself, or had to be killed, proves nothing.
   */
  async abandon(): Promise<boolean> {
    if (this.child.exitCode === null && this.child.signalCode === null)
      this.child.kill("SIGTERM");
    await this.close();
    return this.child.exitCode === 0 || this.child.signalCode === "SIGTERM";
  }

  async close(): Promise<void> {
    this.closeRequested = true;
    this.fail("client_closed");
    this.listeners.clear();
    await this.cleanupOwned();
  }

  // Repeated observation returns the same retained facts without another signal.
  // exitCode/signalCode properties or cleanupState alone are not this witness.
  closeAndObserve(): Promise<ChildTerminalObservation> {
    if (!this.terminalObservation)
      this.terminalObservation = this.closeAndObserveOnce();
    return this.terminalObservation;
  }
  private async closeAndObserveOnce(): Promise<ChildTerminalObservation> {
    if (!this.owned)
      throw new BridgeError("refused", "backend_child_not_owned");
    await this.close();
    if (!this.childClosed || !this.terminal)
      throw new BridgeError("unknown", "backend_terminal_unobserved");
    return this.terminal;
  }
}

/**
 * The engine asks GitHub itself, and trusts only the authorities of this Mac. It
 * refuses to ask at all where these name others, as a shell that started the app
 * may do for its own tools.
 */
export function engineEnvironment(
  environment: NodeJS.ProcessEnv,
): NodeJS.ProcessEnv {
  const kept = { ...environment };
  delete kept["SSL_CERT_FILE"];
  delete kept["SSL_CERT_DIR"];
  return kept;
}

export async function spawnCore(
  executable: string,
  profileId: string,
  buildId: string,
  timeoutMs = 2000,
  native?: NativeCoreLaunch,
): Promise<Client> {
  const profileOwner = native?.profile;
  let released = false;
  const release = (): void => {
    if (!profileOwner || released) return;
    released = true;
    const result = profileOwner.close();
    if (result.state !== "closed")
      throw new BridgeError(result.state, result.code);
  };
  let child: ChildProcessWithoutNullStreams;
  let shellMetadata: Buffer | undefined;
  try {
    const codexRead = native ? copyNativeCodexReadLaunch(native) : undefined;
    refuseInvalidStartup(native);
    if (native?.abandon?.aborted) throw new StartAbandoned(true);
    if (!isAbsolute(executable))
      throw new BridgeError("refused", "executable_path_required");
    if (
      !validate("Handshake", {
        protocolMajor,
        protocolMinor,
        buildId,
        profileId,
      })
    )
      throw new BridgeError("refused", "invalid_handshake");
    if (!Number.isFinite(timeoutMs) || timeoutMs <= 0 || timeoutMs > 30000)
      throw new BridgeError("refused", "invalid_deadline");
    const args = ["serve", "--profile", profileId];
    if (native) {
      refuseInvalidNative(native);
      if (!profileOwner)
        throw new BridgeError("refused", "invalid_native_launch");
      const selected = profileOwner.beforeSpawn();
      if (selected.state !== "qualified")
        throw new BridgeError(selected.state, selected.code);
      const binding = selected.binding;
      if (binding.profileId !== profileId)
        throw new BridgeError("refused", "profile_binding_mismatch");
      args.push(...nativeArguments(native, binding));
    }
    args.push(...startupArguments(native, codexRead));
    shellMetadata = copyShellMetadata(native);
    if (shellMetadata) args.push("--shell-support-fd", "3");
    // stdin/stdout/stderr remain pipes in both variants. The fourth stream is
    // private startup input only, never part of the ordinary RPC protocol.
    child = spawn(executable, args, {
      env: engineEnvironment(process.env),
      stdio: [
        "pipe",
        "pipe",
        "pipe",
        ...(shellMetadata ? (["pipe"] as const) : []),
        ...(native?.desktopLifetime
          ? [
              ...(shellMetadata ? [] : (["ignore"] as const)),
              ...native.desktopLifetime,
            ]
          : []),
      ],
    }) as ChildProcessWithoutNullStreams;
  } catch (error) {
    // No child was returned: release only this launch's qualified descriptors.
    release();
    throw error;
  }
  const client = new Client(
    child,
    true,
    release,
    native?.onLifecycleObservation,
    native?.hostLifetimeId !== undefined && native.childLaunchId !== undefined
      ? {
          hostLifetimeId: native.hostLifetimeId,
          childLaunchId: native.childLaunchId,
        }
      : undefined,
    native?.onStartReading,
  );
  let metadataPipe: Writable | undefined;
  try {
    const startupDeadline = performance.now() + timeoutMs;
    if (shellMetadata) {
      const stream = child.stdio[3];
      if (!stream || !("end" in stream) || typeof stream.end !== "function")
        throw new BridgeError("unavailable", "shell_metadata_pipe_unavailable");
      metadataPipe = stream as Writable;
      await unlessAbandoned(
        writeShellMetadata(metadataPipe, shellMetadata, timeoutMs),
        native?.abandon,
      );
    }
    const handshakeBudget = shellMetadata
      ? startupDeadline - performance.now()
      : timeoutMs;
    if (handshakeBudget <= 0)
      throw new BridgeError("unavailable", "shell_metadata_startup_timeout");
    await unlessAbandoned(
      client.handshake(
        { protocolMajor, protocolMinor, buildId, profileId },
        handshakeBudget,
        timeoutMs,
      ),
      native?.abandon,
    );
    return client;
  } catch (error) {
    metadataPipe?.destroy();
    if (native?.abandon?.aborted) {
      // A cleanup that is not confirmed is thrown as such, and an engine that
      // had failed and did not end cleanly keeps the reason of its failure.
      const clean = await client.abandon();
      if (clean || error instanceof StartAbandoned)
        throw new StartAbandoned(clean);
      throw error;
    }
    await client.close();
    throw error;
  }
}
