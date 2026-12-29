// The desktop's one connection to the Go engine.
//
// A request goes through one check, is registered, takes the next sequence of its
// lane and is written once (pending.ts). Its answer settles it (correlation.ts).
// Without one in time, what it costs is decided in call.ts: a pure read ends
// alone and its late answer is dropped (expired.ts), a lost effect is unknown,
// never sent again, and ends the connection.
//
// A connection ends for good (ending.ts) with the first of these: close(), a
// frame that is malformed or answers nothing that was asked, a final call without
// an answer, an engine that leaves the question unanswered too (alive.ts), the
// end of its pipe or of its child. The loss is told in that tick, every request
// under way ends with it, and the end of the child is told once its exit was
// seen, or was not in time.
import { randomUUID } from "node:crypto";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { kindOf } from "./call.ts";
import { Ending } from "./ending.ts";
import { BridgeError } from "./errors.ts";
import { Decoder } from "./frame.ts";
import {
  lifecycleIdentity,
  type BackendLifecycleObservation,
  type ChildTerminalObservation,
} from "./lifecycle.ts";
import { Listeners, type ClientEnd, type EventListener } from "./listeners.ts";
import { PendingCalls } from "./pending.ts";
import { Pipe } from "./pipe.ts";
import { watchReading } from "./reading.ts";
import { normalizeNativeRefusalResponse } from "./refusal.ts";
import { createSequencer } from "./sequence.ts";
import {
  validate,
  type Context,
  type EventData,
  type Handshake,
  type Identity,
  type Json,
  type Outcome,
  type Response,
} from "./wire.ts";

// Trusted Electron host only. No renderer IPC, endpoint discovery or automatic restart.
export class Client {
  private context: Context | undefined;
  private identity: Identity | undefined;
  private connecting = false;
  private diagnosticBytes = 0;
  private readonly decoder = new Decoder();
  private readonly sequencer = createSequencer();
  private readonly listeners = new Listeners();
  private readonly pipe: Pipe;
  private readonly calls: PendingCalls;
  private readonly ending: Ending;

  constructor(
    child: ChildProcessWithoutNullStreams,
    owned = false,
    onLifecycleObservation?: (observation: BackendLifecycleObservation) => void,
    identity?: Readonly<{
      hostLifetimeId: string;
      childLaunchId: string;
    }>,
    // Told each time the engine says that its start still reads.
    onStartReading?: () => void,
  ) {
    this.pipe = new Pipe(child);
    this.calls = new PendingCalls({
      stopped: () => this.ending.stopped,
      context: () => this.context,
      pipeFull: () => this.pipe.full,
      write: (bytes) => this.write(bytes),
      fail: (...why) => this.ending.fail(...why),
      adopt: (verified, context) => {
        Object.freeze(verified.capabilities);
        this.identity = Object.freeze(verified);
        this.context = Object.freeze({ ...context });
      },
      startReads: () => onStartReading?.(),
    });
    this.ending = new Ending({
      child,
      owned,
      connected: () => this.context !== undefined,
      calls: this.calls,
      listeners: this.listeners,
      pipe: this.pipe,
      identity: lifecycleIdentity(identity),
      observed: onLifecycleObservation,
    });
    const reading = watchReading(() => this.calls.startReading());
    this.pipe.attach({
      data: (bytes) => this.read(bytes),
      end: () => this.readEnd(),
      streamError: () => this.ending.fail("transport_failed"),
      diagnostic: (bytes) => {
        this.diagnosticBytes = Math.min(
          65536,
          this.diagnosticBytes + bytes.length,
        );
        reading(bytes);
      },
      childError: () => this.ending.childError(),
      childClose: (exitCode, signal) =>
        this.ending.childClose(exitCode, signal),
    });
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
      await this.calls.send({
        method: "core.handshake",
        body: hello as unknown as Json,
        id: randomUUID(),
        kind: "plain",
        timeoutMs,
        handshake: hello,
        movedMs,
      });
      if (this.ending.stopped || !this.identity)
        throw new BridgeError("unknown", "backend_unavailable");
      return this.identity;
    } finally {
      this.connecting = false;
      this.calls.startSettled();
    }
  }

  // Trusted host composition consumes the already validated handshake context.
  // This never issues another handshake or derives identity from caller input.
  get verifiedContext(): Readonly<Context> {
    if (this.ending.stopped)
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

  get savedSettings(): boolean {
    return this.identity?.savedSettings === true;
  }

  // Whether the engine said in its hello that its profile takes mutations.
  get verifiedProfileMutations(): boolean {
    void this.verifiedContext;
    return this.identity?.profileMutations === true;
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
    return this.calls.send({
      ...options,
      method,
      body,
      id: options.id ?? randomUUID(),
      timeoutMs: options.timeoutMs ?? 2000,
      kind: kindOf(method, Boolean(options.late)),
    });
  }

  /**
   * Until the returned release no effect waits past its own limit: for a Quit or an owner's Stop that waits behind it. One that already does is lost
   * at once, and the client with it.
   */
  hurry(): () => void {
    return this.calls.hurry();
  }

  subscribe(listener: EventListener): () => void {
    return this.listeners.subscribe(listener);
  }

  /**
   * Tells in the same tick that a connected backend is gone although nobody
   * asked for its end, which `onEnded` may tell only seconds later. A loss that
   * came before is told to a new listener at once.
   */
  onLost(listener: () => void): () => void {
    return this.listeners.onLost(listener);
  }

  /**
   * Tells how the child ended. A child whose exit is not seen in time is told
   * as unobserved, and once more if its exit is seen after all. An end that was
   * told already is told to a new listener at once.
   */
  onEnded(listener: (end: ClientEnd) => void): () => void {
    return this.listeners.onEnded(listener);
  }

  /** Whether `onEnded` told an exit that was seen. */
  get ended(): boolean {
    return this.listeners.ended;
  }

  get cleanupState(): "none" | "pending" | "confirmed" | "unknown" {
    return this.ending.cleanupState;
  }

  get diagnosticByteCount(): number {
    return this.diagnosticBytes;
  }

  get lifecycleObservations(): readonly BackendLifecycleObservation[] {
    return this.ending.lifecycleObservations;
  }

  /** Ends an engine that is still starting; whether it left nothing behind. */
  abandon(): Promise<boolean> {
    return this.ending.abandon();
  }

  close(): Promise<void> {
    return this.ending.close();
  }

  /** Closes, and tells the exit of the child as it was seen. */
  closeAndObserve(): Promise<ChildTerminalObservation> {
    return this.ending.closeAndObserve();
  }

  private write(bytes: Buffer): void {
    try {
      this.pipe.write(bytes);
    } catch {
      this.ending.fail("transport_failed");
    }
  }

  private read(bytes: Buffer): void {
    try {
      this.decoder.push(bytes, (value) => this.receive(value));
    } catch {
      this.ending.fail("protocol_violation");
    }
  }

  private readEnd(): void {
    try {
      this.decoder.finish();
      this.ending.fail("transport_ended");
    } catch {
      this.ending.fail("truncated_frame");
    }
  }

  private receive(value: unknown): void {
    if (this.ending.stopped) return;
    if (validate("Event", value)) {
      const event = (value as { params: EventData }).params;
      const admission = this.sequencer.admit(event, this.context);
      if (admission.admitted) this.listeners.tellEvent(event, admission.stale);
      else this.ending.fail(admission.code);
      return;
    }
    normalizeNativeRefusalResponse(value);
    if (!validate("Response", value)) {
      this.ending.fail("invalid_response");
      return;
    }
    this.calls.answer(value as Response);
  }
}
