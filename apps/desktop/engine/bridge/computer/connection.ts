import { validSetupEffects } from "../../../ipc/configuration/receipt.ts";
import { randomUUID } from "node:crypto";
import { isDeepStrictEqual } from "node:util";
import type { Client } from "../client.ts";
import {
  BridgeError,
  ReadExpiredError,
  RequestNotSentError,
} from "../errors.ts";
import type { CallLoss, SettingsDocuments, SettingsReply } from "./settings.ts";
import {
  validate,
  type ComputerConnectorConnect,
  type ComputerConnectorConnected,
  type ComputerConnectorObserved,
  type ComputerConnectorReport,
  type ComputerConnectorSession,
  type ComputerConnectorSignal,
  type ComputerConnectorStarted,
  type ComputerConnectorStopped,
  type ComputerResumeSignal,
  type ComputerResumeSignalled,
  type Json,
  type Outcome,
} from "../wire.ts";

// The desktop's side of the connector's life. Go starts, stops, repairs,
// resumes and watches the connector; this asks once for what the owner or the
// host wants and holds the newest state Go shows. A command whose answer was
// lost is not sent again: what became of it is read.

/** The newest state Go showed. */
export type ConnectionSeen = Readonly<
  Omit<ComputerConnectorObserved, "reports">
>;

export type ConnectionReply<A> = SettingsReply &
  CallLoss &
  Readonly<{ answer?: A }>;

type Documents = Pick<SettingsDocuments, "refresh">;

type Answer =
  | ComputerConnectorStarted
  | ComputerConnectorStopped
  | ComputerConnectorConnected
  | ComputerResumeSignalled
  | Readonly<{ status: "done" }>;

// The client's longest wait for one answer.
const answerMillis = 30_000;
// A start waits for the tunnel client and a Stop for the work under way; Go
// bounds both itself.
const ownerMillis = 5 * 60_000;
// Go answers a bounded Stop at its deadline; the answer still has to arrive.
const graceMillis = 2_000;
const observeMillis = 15_000;
// A state that did not move is asked about again after this long: a Go owner
// that closed answers at once.
const pauseMillis = 1_000;
const lookMillis = 500;

// Only a request that provably never left is a refusal. One that outlived the
// client's wait did leave.
const notSent = (error: unknown): boolean =>
  error instanceof RequestNotSentError ||
  (error instanceof BridgeError &&
    !(error instanceof ReadExpiredError) &&
    (error.state === "refused" ||
      error.code === "handshake_required" ||
      (error.state === "unavailable" && error.code === "backend_unavailable")));

// What the window does with news is not this reader's to fail over: the watch
// goes on, and the next state is told again.
function told(listener: () => void): void {
  try {
    listener();
  } catch {
    // Nothing is kept of it: the state is held here for whoever asks.
  }
}

export class ConnectionBridge {
  private shown: ConnectionSeen | undefined;
  private sequence = 0n;
  private reported = 0n;
  private listener:
    | Readonly<{
        changed: (seen: ConnectionSeen) => void;
        report: (report: ComputerConnectorReport) => void;
      }>
    | undefined;
  private loop: Promise<void> | undefined;
  private stopRequested = false;
  private wake: (() => void) | undefined;
  private signals: Promise<unknown> = Promise.resolve();
  private held: Readonly<ComputerConnectorSession> | undefined;
  private wanted: boolean | undefined;

  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
    private readonly documents: Documents,
  ) {}

  /**
   * The newest state Go showed, nothing before the first observation. A core
   * that is gone leaves it: what it ran is not known to have ended.
   */
  get seen(): ConnectionSeen | undefined {
    return this.shown;
  }

  /**
   * The session of the newest observation: of the running connector, or the
   * last one of this run once it closed. An open one that does not run, as
   * while it starts or after a close of unknown outcome, is not one to read.
   * Nothing once the core is gone, and nothing outlives the observation that
   * carried it. Equal answers are one object, so a holder can ask whether it
   * is still the one.
   */
  get session(): Readonly<ComputerConnectorSession> | undefined {
    const said = this.shown?.session;
    if (!said || (said.open && !this.shown?.running) || this.gone())
      return (this.held = undefined);
    const context = this.client.verifiedContext;
    if (
      said.binding.profileId !== context.profileId ||
      said.binding.backendGeneration !== context.backendGeneration
    )
      return (this.held = undefined);
    if (!isDeepStrictEqual(this.held, said))
      this.held = Object.freeze({
        ...said,
        binding: Object.freeze({ ...said.binding }),
      });
    return this.held;
  }

  /**
   * Whether the connector ran under this core and no Stop of the owner or of the
   * folder flow was done since. It stays true while a lost client is recovered.
   * Undefined where the core ran none and stopped none.
   */
  get ran(): boolean | undefined {
    return this.wanted;
  }

  // Shows every newer state and each recovery report once, from now on.
  follow(
    changed: (seen: ConnectionSeen) => void,
    report: (report: ComputerConnectorReport) => void,
  ): void {
    if (this.listener || this.stopRequested) return;
    this.listener = { changed, report };
    this.loop = this.watch();
  }

  /** Ends the watching. The observation under way ends with the core. */
  unfollow(): Promise<void> {
    this.stopRequested = true;
    this.wake?.();
    return this.loop ?? Promise.resolve();
  }

  /** One observation of the state as it now is. */
  async read(): Promise<ConnectionSeen | undefined> {
    try {
      await this.observe("0");
    } catch {
      return undefined;
    }
    return this.shown;
  }

  /** To resume is the folder flow's start, which no owner pressed. */
  start(
    kind: "start" | "repair" | "resume",
  ): Promise<ConnectionReply<ComputerConnectorStarted>> {
    return this.command(
      "computer.connector.start",
      kind === "resume" ? { kind: "start", resume: true } : { kind },
      "ComputerConnectorStart",
      "ComputerConnectorStarted",
    );
  }

  /**
   * A deadline bounds only the waiting: the halt runs all the same. A renewed
   * one is the owner's, asked by Farol for a Stop of his without an answer. A
   * change is the folder flow's, which may be given back.
   */
  async stop(
    kind: "owner" | "quit" | "renewed" | "change",
    deadlineAt?: number,
  ): Promise<ConnectionReply<ComputerConnectorStopped>> {
    const reply = await this.command<ComputerConnectorStopped>(
      "computer.connector.stop",
      {
        ...(kind === "change" ? { kind: "owner", resume: true } : { kind }),
        ...(deadlineAt === undefined
          ? {}
          : { deadlineMillis: String(Math.max(0, Math.round(deadlineAt))) }),
      },
      "ComputerConnectorStop",
      "ComputerConnectorStopped",
      deadlineAt,
    );
    if (
      (kind === "owner" || kind === "renewed" || kind === "change") &&
      reply.status === "done" &&
      !this.shown?.running
    )
      this.wanted = false;
    return reply;
  }

  /** Saves what was entered and connects. The key crosses once. */
  connect(
    input: ComputerConnectorConnect,
  ): Promise<ConnectionReply<ComputerConnectorConnected>> {
    return this.command(
      "computer.connector.connect",
      { ...input, afterStops: this.seen?.ownerStops ?? "0" } as unknown as Json,
      "ComputerConnectorConnect",
      "ComputerConnectorConnected",
    );
  }

  // Events of the host reach Go in the order they happened.
  signal(kind: ComputerConnectorSignal["kind"]): Promise<SettingsReply> {
    const sent = this.signals.then(() => this.deliver(kind));
    this.signals = sent;
    return sent;
  }

  // An event that never left is sent again while its core lives: a lost wake
  // would leave Go asleep until the next one.
  private async deliver(
    kind: ComputerConnectorSignal["kind"],
  ): Promise<SettingsReply> {
    for (;;) {
      const reply = await this.command(
        "computer.connector.signal",
        { kind },
        "ComputerConnectorSignal",
        "ComputerConnectorSignalled",
      );
      if (!reply.unrun || this.gone() || this.stopRequested) return reply;
      await new Promise<void>((resolve) => {
        setTimeout(resolve, pauseMillis).unref();
      });
    }
  }

  resume(
    signal: ComputerResumeSignal,
  ): Promise<ConnectionReply<ComputerResumeSignalled>> {
    return this.command(
      "computer.resume.signal",
      signal as unknown as Json,
      "ComputerResumeSignal",
      "ComputerResumeSignalled",
    );
  }

  // One command, asked once. It is waited for past the client's longest wait,
  // as long as its core lives, because its owner works to its own end.
  private async command<A extends Answer>(
    method: string,
    body: Json,
    shape: string,
    answer: string,
    deadlineAt?: number,
  ): Promise<ConnectionReply<A>> {
    if (!validate(shape, body))
      return { status: "refused", code: "SETTINGS_INPUT_INVALID" };
    const left =
      deadlineAt === undefined
        ? answerMillis + ownerMillis
        : Math.max(0, deadlineAt - Date.now()) + graceMillis;
    const timeoutMs = Math.min(answerMillis, Math.round(left));
    const id = randomUUID();
    const operationId = randomUUID();
    let reply: ConnectionReply<A>;
    try {
      const outcome = await this.patient(
        method,
        body,
        { id, operationId, timeoutMs },
        Math.max(0, Math.round(left) - timeoutMs),
      );
      reply = this.judge<A>(outcome, id, operationId, answer);
    } catch (error) {
      reply = {
        ...(notSent(error)
          ? {
              status: "refused" as const,
              code: "SETTINGS_UNAVAILABLE",
              unrun: true as const,
            }
          : { status: "unknown" as const }),
        ...(this.gone() ? { gone: true as const } : {}),
      };
    }
    // What the command left, and what a lost answer left behind, is read;
    // nothing is asked again. A signal changes nothing that a caller reads.
    if (method !== "computer.connector.signal" && !reply.unrun && !this.gone())
      await Promise.all([this.read(), this.documents.refresh()]);
    return reply;
  }

  private judge<A extends Answer>(
    outcome: Outcome,
    id: string,
    operationId: string,
    shape: string,
  ): ConnectionReply<A> {
    if (!this.answers(outcome, id, operationId)) return { status: "unknown" };
    if (outcome.status === "refused")
      return { status: "refused", code: "SETTINGS_INPUT_INVALID" };
    if (outcome.status === "unavailable")
      return {
        status: "refused",
        code: "SETTINGS_UNAVAILABLE",
        // Every handler of the core was taken: the call did not run.
        ...(outcome.code === "handler_backpressure"
          ? { unrun: true as const }
          : {}),
      };
    // A repeated operation, among others, says nothing about what was done.
    if (outcome.status !== "ok" || !validate(shape, outcome.data))
      return { status: "unknown" };
    const answer = outcome.data as unknown as A;
    // The wire enum and status form one discriminated setup answer.
    if (
      "step" in answer &&
      ((answer.recoveryDisposition === "kept") !==
        (answer.credentials === "not-started") ||
        (answer.recoveryDisposition === "held") !==
          (answer.recovery !== undefined) ||
        !validSetupEffects(
          answer.step,
          answer.status === "done" ? "completed" : answer.status,
          answer.credentials,
          answer.connection,
        ))
    )
      return { status: "unknown" };
    return {
      status: answer.status,
      ...("code" in answer && answer.code !== undefined
        ? { code: answer.code }
        : {}),
      answer,
    };
  }

  private answers(
    outcome: Outcome,
    id: string,
    operationId: string | undefined,
  ): boolean {
    const context = this.client.verifiedContext;
    return (
      validate("Outcome", outcome) &&
      outcome.requestId === id &&
      outcome.operationId === operationId &&
      outcome.context.profileId === context.profileId &&
      outcome.context.backendGeneration === context.backendGeneration
    );
  }

  // The call that outlasted the client's wait is still the same one: its answer
  // is taken when it comes.
  private patient(
    method: string,
    body: Json,
    options: Readonly<{ id: string; operationId: string; timeoutMs: number }>,
    waitMs: number,
  ): Promise<Outcome> {
    return new Promise((resolve, reject) => {
      let looking: NodeJS.Timeout | undefined;
      const late = (outcome: Outcome) => {
        clearInterval(looking);
        resolve(outcome);
      };
      this.client
        .request(method, body, { ...options, late })
        .then(resolve, (error: unknown) => {
          if (!(error instanceof ReadExpiredError)) return reject(error);
          const until = Date.now() + waitMs;
          looking = setInterval(() => {
            if (!this.gone() && Date.now() < until) return;
            clearInterval(looking);
            reject(error);
          }, lookMillis);
        });
    });
  }

  private gone(): boolean {
    try {
      void this.client.verifiedContext;
      return false;
    } catch {
      return true;
    }
  }

  // One observation after a sequence. A state that is not newer changes
  // nothing.
  private async observe(after: string): Promise<boolean> {
    const id = randomUUID();
    const outcome: Outcome = await this.client.request(
      "computer.connector.observe",
      { after, deadlineMillis: String(Date.now() + observeMillis - 1_000) },
      // A slow answer ends this read only, never the pipe.
      { id, timeoutMs: observeMillis, late: () => {} },
    );
    if (
      !this.answers(outcome, id, undefined) ||
      outcome.status !== "ok" ||
      !validate("ComputerConnectorObserved", outcome.data)
    )
      return false;
    const { reports, ...seen } =
      outcome.data as unknown as ComputerConnectorObserved;
    for (const report of reports) {
      const sequence = BigInt(report.sequence);
      if (sequence <= this.reported || !this.listener) continue;
      this.reported = sequence;
      told(() => this.listener?.report(report));
    }
    const sequence = BigInt(seen.sequence);
    if (sequence <= this.sequence) return false;
    this.sequence = sequence;
    const shown = (this.shown = Object.freeze(seen));
    if (shown.running) this.wanted = true;
    told(() => this.listener?.changed(shown));
    return true;
  }

  private async watch(): Promise<void> {
    while (!this.stopRequested) {
      try {
        if (await this.observe(String(this.sequence))) continue;
      } catch (error) {
        if (
          !(error instanceof RequestNotSentError) &&
          !(error instanceof ReadExpiredError)
        )
          return;
      }
      if (this.gone() || this.stopRequested) return;
      await new Promise<void>((resolve) => {
        const timer = setTimeout(resolve, pauseMillis);
        timer.unref();
        this.wake = () => {
          clearTimeout(timer);
          resolve();
        };
      });
      this.wake = undefined;
    }
  }
}
