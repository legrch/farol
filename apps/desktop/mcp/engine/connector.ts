import { normalizeNativeRefusalResponse } from "../../bridge/refusal";
import { randomUUID } from "node:crypto";
import type { EventEmitter } from "node:events";
import { createConnection } from "node:net";
import { BridgeError, RequestNotSentError } from "../../bridge/errors.ts";
import { connectorProcessMethods } from "./process.ts";
import { handoffOffered, type HandoffMethod } from "./handoff.ts";
import { Decoder, frame } from "../../bridge/frame.ts";
import { leaseAnswerMillis, queuedAnswerMillis } from "../../bridge/lane.ts";
import {
  maxFrameBytes,
  protocolMajor,
  protocolMinor,
  validate,
  type ComputerConnectorBinding,
  type ComputerConnectorEndpoint,
  type ComputerConnectorHello,
  type Context,
  type Identity,
  type Json,
  type Outcome,
  type Request,
  type Response,
} from "../../bridge/wire.ts";

// Only stream IO is injectable. This seam cannot launch or select a backend.
export interface ConnectorSocket {
  readonly destroyed: boolean;
  readonly writable: boolean;
  readonly writableLength: number;
  on: EventEmitter["on"];
  off: EventEmitter["off"];
  write(bytes: Uint8Array): boolean;
  destroy(): void;
}
export type ConnectorSocketFactory = (socketPath: string) => ConnectorSocket;

type Pending = {
  callerId: string;
  resolve: (outcome: Outcome) => void;
  reject: (error: BridgeError) => void;
  timer: ReturnType<typeof setTimeout>;
  // Set for a call that names no deadline: it bounds how often `timer` may
  // start anew.
  cap?: ReturnType<typeof setTimeout>;
  submitted: boolean;
  handshake: boolean;
  operationId?: string;
};
type Connection = {
  resolve: (identity: Identity) => void;
  reject: (error: BridgeError) => void;
  timer: ReturnType<typeof setTimeout>;
  submitted: boolean;
};
type Phase = "new" | "opening" | "binding" | "handshake" | "ready" | "stopped";
export type ConnectorTerminal = Readonly<{
  reason:
    | "closed"
    | "transport_ended"
    | "transport_closed"
    | "transport_failed"
    | "timeout"
    | "refused"
    | "unavailable"
    | "protocol_violation";
  phase: Exclude<Phase, "stopped">;
  submittedPendingCount: number;
  submittedEffectCount: number;
  binding: Readonly<ComputerConnectorBinding>;
}>;

// Fixed classifications only: never retain peer text or an exception message.
function terminalReason(code: string): ConnectorTerminal["reason"] {
  switch (code) {
    case "connector_closed":
      return "closed";
    case "connector_transport_ended":
      return "transport_ended";
    case "connector_transport_closed":
      return "transport_closed";
    case "connector_transport_failed":
      return "transport_failed";
    case "connector_timeout":
    case "response_timeout":
      return "timeout";
    case "connector_protocol_refused":
      return "refused";
    case "connector_unavailable":
    case "backpressure":
      return "unavailable";
    default:
      return "protocol_violation";
  }
}

const workspaceMethods = new Set([
  "computer.workspace.read",
  "computer.workspace.list",
  "computer.workspace.search",
  "computer.workspace.catalogue",
  "computer.workspace.bootstrap",
  "computer.workspace.mutation.read",
  "computer.connector.verify",
  "computer.connector.catalogueverify",
  "computer.connector.verification",
]);
// This connection's membership of the launch root: its join, its departure and
// the waiting read by which a Stop reaches it.
const memberMethods = new Set([
  "computer.member.join",
  "computer.member.leave",
  "computer.member.observe",
]);
// The operations log, which this process writes through the backend. Recording
// is not an effect of this connector: each answer says what became of it.
const logMethods = new Set([
  "operation.log.append",
  "operation.log.labels",
  "operation.log.lookup",
  "operation.log.flush",
]);
const effectMethods = new Set([
  "computer.workspace.write",
  "computer.workspace.edit",
  "computer.workspace.remove",
  "computer.process.start",
  "computer.process.cancel",
  "task.handoff.create",
  "task.handoff.message",
  "task.handoff.continue",
  "task.handoff.stop",
]);
const validTimeout = (value: number): boolean =>
  Number.isFinite(value) && value > 0 && value <= 30000;

// Trusted host only. The constructor's protected endpoint is snapshotted once;
// no renderer endpoint, authority issuance, discovery, child or replay exists here.
export class SocketConnectorClient {
  readonly #endpoint: ComputerConnectorEndpoint;
  readonly #socketFactory: ConnectorSocketFactory;
  private phase: Phase = "new";
  #socket: ConnectorSocket | undefined;
  private decoder = new Decoder();
  // Keyed by wire ID. Every request carries the next sequence under this
  // stream's nonce, so the stream keeps constant state and has no request
  // cap; the backend refuses replays and gaps. Reconnecting uses a new client.
  private pending = new Map<string, Pending>();
  readonly #nonce = randomUUID();
  #sequence = 0n;
  private connection: Connection | undefined;
  private context: Readonly<Context> | undefined;
  private identity: Readonly<Identity> | undefined;
  private writerBusy = false;
  #terminal: ConnectorTerminal | undefined;
  #hasUnresolvedEffect = false;
  #terminalObservers = new Set<(terminal: ConnectorTerminal) => void>();

  constructor(
    endpoint: ComputerConnectorEndpoint,
    socketFactory: ConnectorSocketFactory = (path) =>
      createConnection({ path }),
  ) {
    try {
      if (!validate("ComputerConnectorEndpoint", endpoint)) throw Error();
      const selected = {
        binding: Object.freeze({ ...endpoint.binding }),
        socketPath: endpoint.socketPath,
        token: endpoint.token,
      };
      if (
        !validate("ComputerConnectorEndpoint", selected) ||
        !selected.socketPath.startsWith("/") ||
        selected.socketPath.includes("\0")
      )
        throw Error();
      this.#endpoint = Object.freeze(selected);
      this.#socketFactory = socketFactory;
    } catch {
      throw new BridgeError("refused", "invalid_connector_endpoint");
    }
  }

  // One attempt, one deadline covering socket opening, binding ACK and handshake.
  // Identity always derives from the selected endpoint, never another caller DTO.
  connect(timeoutMs = 2000): Promise<Identity> {
    if (this.phase !== "new")
      return Promise.reject(
        new BridgeError("refused", "connector_already_used"),
      );
    if (!validTimeout(timeoutMs))
      return Promise.reject(new BridgeError("refused", "invalid_deadline"));
    this.phase = "opening";
    return new Promise((resolve, reject) => {
      this.connection = {
        resolve,
        reject,
        timer: setTimeout(() => this.fail("connector_timeout"), timeoutMs),
        submitted: false,
      };
      try {
        this.#socket = this.#socketFactory(this.#endpoint.socketPath);
        this.#socket.on("error", this.onError);
        this.#socket.on("close", this.onClose);
        this.#socket.on("end", this.onEnd);
        this.#socket.on("data", this.onData);
        this.#socket.on("drain", this.onDrain);
        this.#socket.on("connect", this.onConnect);
      } catch {
        this.fail("connector_unavailable");
      }
    });
  }

  get verifiedContext(): Readonly<Context> {
    if (this.phase === "stopped")
      throw new BridgeError("unavailable", "connector_unavailable");
    if (this.phase !== "ready" || !this.context)
      throw new BridgeError("unavailable", "handshake_required");
    return this.context;
  }

  get terminal(): ConnectorTerminal | undefined {
    return this.#terminal;
  }

  // Sticky for this original stream's lifetime. Later results and cleanup cannot
  // prove what its caller observed; retain no operation IDs or effect content.
  get hasUnresolvedEffect(): boolean {
    return this.#hasUnresolvedEffect;
  }

  // One content-free observation of this exact stream, including late callers.
  // Observers cannot alter request settlement or interrupt stream cleanup.
  onTerminal(observer: (terminal: ConnectorTerminal) => void): () => void {
    const notify = (terminal: ConnectorTerminal): void => {
      try {
        observer(terminal);
      } catch {
        /* Observation has no authority over transport cleanup. */
      }
    };
    if (this.#terminal) notify(this.#terminal);
    else this.#terminalObservers.add(notify);
    return () => {
      this.#terminalObservers.delete(notify);
    };
  }

  // Structurally compatible with Pick<Client, "request"> for ComputerBridge.
  request(
    method: string,
    body: Json,
    options: { id?: string; operationId?: string; timeoutMs?: number } = {},
  ): Promise<Outcome> {
    if (this.phase === "stopped")
      return Promise.reject(
        new BridgeError("unavailable", "connector_unavailable"),
      );
    if (this.phase !== "ready")
      return Promise.reject(
        new BridgeError("unavailable", "handshake_required"),
      );
    const effect = effectMethods.has(method);
    const processMethod = connectorProcessMethods.includes(method);
    const selectedRead = method === "task.codex.selected.read";
    const handoff = method.startsWith("task.handoff.");
    if (
      (!workspaceMethods.has(method) &&
        !memberMethods.has(method) &&
        !logMethods.has(method) &&
        !effect &&
        !processMethod &&
        !selectedRead &&
        !handoff) ||
      (handoff &&
        !handoffOffered(this.identity?.capabilities ?? [])?.has(
          method as HandoffMethod,
        )) ||
      (processMethod &&
        !connectorProcessMethods.every(
          (candidate) =>
            this.identity?.capabilities.filter(
              (capability) => capability === candidate,
            ).length === 1,
        )) ||
      (selectedRead &&
        this.identity?.capabilities.filter(
          (capability) => capability === method,
        ).length !== 1)
    )
      return Promise.reject(
        new BridgeError("unsupported", "connector_method_unsupported"),
      );
    if (selectedRead && !validate("TaskSelectedCodexReadRequest", body))
      return Promise.reject(
        new BridgeError("refused", "selected_codex_read_input_invalid"),
      );
    if (effect && !validate("id", options.operationId))
      return Promise.reject(
        new BridgeError("refused", "connector_operation_id_required"),
      );
    if (!effect && options.operationId !== undefined)
      return Promise.reject(
        new BridgeError("refused", "connector_operation_id_forbidden"),
      );
    return this.send(
      method,
      body,
      options.id ?? randomUUID(),
      options.timeoutMs,
      options.operationId,
    );
  }

  // Closes this exact stream only. It cannot settle or cancel backend-owned work.
  close(): Promise<void> {
    this.fail("connector_closed");
    return Promise.resolve();
  }

  private onConnect = (): void => {
    if (this.phase !== "opening") {
      if (this.phase !== "stopped") this.fail("unexpected_connector_connect");
      return;
    }
    const hello: ComputerConnectorHello = {
      binding: this.#endpoint.binding,
      token: this.#endpoint.token,
    };
    let bytes: Buffer;
    try {
      if (!validate("ComputerConnectorHello", hello)) throw Error();
      bytes = frame(hello);
      if (bytes.length > 8192 + 4) throw Error();
    } catch {
      this.fail("invalid_connector_hello", "refused");
      return;
    }
    if (!this.canWrite(bytes.length)) {
      this.fail("connector_unavailable");
      return;
    }
    this.phase = "binding";
    this.write(bytes);
  };
  private onData = (bytes: Buffer): void => {
    if (this.phase === "stopped") return;
    try {
      this.decoder.push(bytes, (value) => this.receive(value));
    } catch {
      this.fail("connector_protocol_violation");
    }
  };
  private onEnd = (): void => {
    try {
      this.decoder.finish();
      this.fail("connector_transport_ended");
    } catch {
      this.fail("connector_truncated_frame");
    }
  };
  private onError = (): void => this.fail("connector_transport_failed");
  private onDrain = (): void => {
    this.writerBusy = false;
  };
  private onClose = (): void => {
    this.fail("connector_transport_closed");
    this.#socket?.off("error", this.onError);
    this.#socket?.off("close", this.onClose);
    this.#socket = undefined;
  };

  private canWrite(size: number): boolean {
    const socket = this.#socket;
    return (
      !!socket &&
      !socket.destroyed &&
      socket.writable &&
      !this.writerBusy &&
      Number.isSafeInteger(socket.writableLength) &&
      socket.writableLength >= 0 &&
      socket.writableLength + size <= maxFrameBytes + 4
    );
  }
  private write(bytes: Buffer): void {
    try {
      // false still means submitted; drain only permits a future, new request.
      if (!this.#socket!.write(bytes)) this.writerBusy = true;
    } catch {
      // Entering write may have submitted bytes before a synchronous failure.
      this.fail("connector_transport_failed");
    }
  }
  private send(
    method: string,
    body: Json,
    id: string,
    timeoutMs: number | undefined,
    operationId?: string,
    handshake = false,
  ): Promise<Outcome> {
    if (this.phase === "stopped")
      return Promise.reject(
        new BridgeError("unavailable", "connector_unavailable"),
      );
    // Caller and operation IDs are checked against live calls only: the wire
    // sequence is the replay fence and module operation stores own effects.
    const live = [...this.pending.values()];
    if (
      operationId !== undefined &&
      live.some((item) => item.operationId === operationId)
    )
      return Promise.reject(
        new BridgeError("refused", "duplicate_operation_id"),
      );
    const sequence = this.#sequence + 1n;
    if (
      this.pending.size >= 32 ||
      sequence > 18446744073709551615n ||
      this.writerBusy
    )
      return Promise.reject(new RequestNotSentError());
    if (id.startsWith("desktop-poll-") || id.startsWith("desktop-call:"))
      return Promise.reject(new BridgeError("refused", "reserved_request_id"));
    if (live.some((item) => item.callerId === id))
      return Promise.reject(new BridgeError("refused", "duplicate_request_id"));
    if (timeoutMs !== undefined && !validTimeout(timeoutMs))
      return Promise.reject(new BridgeError("refused", "invalid_deadline"));
    if (!validate("id", id))
      return Promise.reject(new BridgeError("refused", "invalid_request"));
    const wireId = `desktop-call:${this.#nonce}:${sequence}`;
    const request: Request = {
      jsonrpc: "2.0",
      id: wireId,
      method,
      params: {
        body,
        ...(handshake ? {} : { context: this.context! }),
        ...(operationId !== undefined ? { operationId } : {}),
      },
    };
    let bytes: Buffer;
    try {
      if (!validate("Request", request))
        return Promise.reject(new BridgeError("refused", "invalid_request"));
      bytes = frame(request);
    } catch {
      return Promise.reject(
        new BridgeError("refused", "invalid_request_frame"),
      );
    }
    if (!this.#socket?.writable || this.#socket.destroyed) {
      this.fail("connector_unavailable");
      return Promise.reject(
        new BridgeError("unavailable", "connector_unavailable"),
      );
    }
    if (!this.canWrite(bytes.length))
      return Promise.reject(new RequestNotSentError());
    this.#sequence = sequence;
    return new Promise((resolve, reject) => {
      const pending: Pending = {
        callerId: id,
        resolve,
        reject,
        handshake,
        ...(operationId !== undefined ? { operationId } : {}),
        submitted: false,
        timer: this.expiry(timeoutMs ?? leaseAnswerMillis),
        ...(timeoutMs === undefined
          ? { cap: this.expiry(queuedAnswerMillis) }
          : {}),
      };
      this.pending.set(wireId, pending);
      pending.submitted = true;
      if (handshake && this.connection) this.connection.submitted = true;
      this.write(bytes);
    });
  }

  private expiry(millis: number): ReturnType<typeof setTimeout> {
    return setTimeout(() => this.fail("response_timeout"), millis);
  }

  // An answer to an earlier call shows the engine at work, and a call sent
  // after it may still be waiting for its turn. The map keeps the order sent.
  private heard(wireId: string): void {
    let later = false;
    for (const [id, pending] of this.pending) {
      if (id === wireId) later = true;
      else if (later && pending.cap !== undefined) {
        clearTimeout(pending.timer);
        pending.timer = this.expiry(leaseAnswerMillis);
      }
    }
  }

  private settle(wireId: string, pending: Pending): void {
    clearTimeout(pending.timer);
    clearTimeout(pending.cap);
    this.pending.delete(wireId);
  }

  private receive(value: unknown): void {
    if (this.phase === "stopped") return;
    if (this.phase === "binding") {
      if (!validate("ComputerConnectorBinding", value)) {
        this.fail("invalid_connector_ack", "refused");
        return;
      }
      const ack = value as ComputerConnectorBinding;
      if (
        Object.entries(this.#endpoint.binding).some(
          ([key, expected]) =>
            ack[key as keyof ComputerConnectorBinding] !== expected,
        )
      ) {
        this.fail("crossed_connector_ack", "refused");
        return;
      }
      this.phase = "handshake";
      void this.send(
        "core.handshake",
        {
          protocolMajor,
          protocolMinor,
          buildId: ack.buildId,
          profileId: ack.profileId,
        },
        randomUUID(),
        30000,
        undefined,
        true,
      ).catch((error: BridgeError) => {
        this.fail(
          error.code,
          error.state === "refused" ? "refused" : undefined,
        );
      });
      return;
    }
    normalizeNativeRefusalResponse(value);
    if (!validate("Response", value)) {
      this.fail("invalid_connector_response");
      return;
    }
    const response = value as Response;
    const pending =
      response.id === null ? undefined : this.pending.get(response.id);
    if (!pending) {
      this.fail("crossed_response_id");
      return;
    }
    this.heard(response.id!);
    const result = response.result;
    if (!result) {
      // Raw peer messages/data are never copied into diagnostics.
      // A protocol fault cannot correlate an effect's operation or prove no write.
      if (pending.operationId !== undefined) {
        this.fail("uncorrelated_effect_response");
        return;
      }
      this.settle(response.id!, pending);
      pending.reject(new BridgeError("refused", "connector_protocol_refused"));
      if (pending.handshake) this.fail("connector_protocol_refused", "refused");
      return;
    }
    const binding = this.#endpoint.binding;
    if (
      result.requestId !== response.id ||
      (pending.operationId === undefined
        ? Object.hasOwn(result, "operationId")
        : result.operationId !== pending.operationId) ||
      result.context.profileId !== binding.profileId ||
      result.context.backendGeneration !== binding.backendGeneration
    ) {
      this.fail("crossed_response_context");
      return;
    }
    if (pending.handshake) {
      if (result.status !== "ok" || !validate("Identity", result.data)) {
        this.fail("invalid_backend_identity", "refused");
        return;
      }
      const identity = result.data as unknown as Identity;
      if (
        identity.protocolMajor !== protocolMajor ||
        identity.protocolMinor !== protocolMinor ||
        identity.buildId !== binding.buildId ||
        identity.profileId !== binding.profileId ||
        identity.backendGeneration !== binding.backendGeneration ||
        identity.maxFrameBytes !== maxFrameBytes
      ) {
        this.fail("wrong_backend_identity", "refused");
        return;
      }
      this.identity = Object.freeze({
        ...identity,
        capabilities: Object.freeze([...identity.capabilities]),
      });
      this.context = Object.freeze({ ...result.context });
      this.phase = "ready";
      if (this.connection) {
        clearTimeout(this.connection.timer);
        this.connection.resolve(this.identity);
        this.connection = undefined;
      }
    }
    if (
      pending.submitted &&
      pending.operationId !== undefined &&
      (result.status === "unknown" ||
        (result.data !== null &&
          typeof result.data === "object" &&
          !Array.isArray(result.data) &&
          "phase" in result.data &&
          result.data.phase === "outcome_unknown"))
    )
      this.#hasUnresolvedEffect = true;
    this.settle(response.id!, pending);
    // The exact wire reply was checked above; return the caller's own ID.
    pending.resolve({ ...result, requestId: pending.callerId });
  }

  private fail(code: string, connectionState?: "refused"): void {
    if (this.phase === "stopped") return;
    const submitted = [...this.pending.values()].filter((p) => p.submitted);
    const submittedEffectCount = submitted.filter(
      (p) => p.operationId !== undefined,
    ).length;
    if (submittedEffectCount > 0) this.#hasUnresolvedEffect = true;
    const terminal: ConnectorTerminal = Object.freeze({
      reason: terminalReason(code),
      phase: this.phase,
      submittedPendingCount: submitted.length,
      submittedEffectCount,
      binding: this.#endpoint.binding,
    });
    this.#terminal = terminal;
    this.phase = "stopped";
    if (this.connection) {
      clearTimeout(this.connection.timer);
      this.connection.reject(
        new BridgeError(
          connectionState ??
            (this.connection.submitted ? "unknown" : "unavailable"),
          code,
        ),
      );
      this.connection = undefined;
    }
    for (const [id, pending] of this.pending) {
      this.settle(id, pending);
      pending.reject(
        new BridgeError(pending.submitted ? "unknown" : "unavailable", code),
      );
    }
    this.context = undefined;
    this.identity = undefined;
    this.decoder = new Decoder();
    const socket = this.#socket;
    if (socket) {
      socket.off("connect", this.onConnect);
      socket.off("data", this.onData);
      socket.off("end", this.onEnd);
      socket.off("drain", this.onDrain);
      // Keep the non-diagnostic error guard until close: destroy may queue an error.
      if (!socket.destroyed) {
        try {
          socket.destroy();
        } catch {
          /* No reconnect or cleanup retry. */
        }
      }
    }
    for (const notify of this.#terminalObservers) {
      this.#terminalObservers.delete(notify);
      notify(terminal);
    }
  }
}
