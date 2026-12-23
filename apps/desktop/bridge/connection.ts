import { randomUUID } from "node:crypto";
import { ReadExpiredError, RequestNotSentError } from "./client.ts";
import type { Client } from "./client.ts";
import type { CallLoss, SettingsDocuments, SettingsReply } from "./settings.ts";
import {
  validate,
  type ComputerConnectorConnect,
  type ComputerConnectorConnected,
  type ComputerConnectorObserved,
  type ComputerConnectorReport,
  type ComputerConnectorSignal,
  type ComputerConnectorStarted,
  type ComputerConnectorStopped,
  type ComputerResumeSignal,
  type ComputerResumeSignalled,
  type Json,
  type Outcome,
} from "./wire.ts";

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

type Documents = Pick<SettingsDocuments, "ask" | "refresh">;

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

  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
    private readonly documents: Documents,
  ) {}

  /** Nothing before the first observation, and nothing once the core is gone. */
  get seen(): ConnectionSeen | undefined {
    return this.gone() ? undefined : this.shown;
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
    return this.seen;
  }

  start(
    kind: "start" | "repair",
  ): Promise<ConnectionReply<ComputerConnectorStarted>> {
    return this.command(
      "computer.connector.start",
      { kind },
      "ComputerConnectorStart",
      "ComputerConnectorStarted",
    );
  }

  /** A deadline bounds only the waiting: the halt runs all the same. */
  stop(
    kind: "owner" | "quit" | "update",
    deadlineAt?: number,
  ): Promise<ConnectionReply<ComputerConnectorStopped>> {
    return this.command(
      "computer.connector.stop",
      {
        kind,
        ...(deadlineAt === undefined
          ? {}
          : { deadlineMillis: String(Math.max(0, Math.round(deadlineAt))) }),
      },
      "ComputerConnectorStop",
      "ComputerConnectorStopped",
      deadlineAt,
    );
  }

  /** Saves what was entered and connects. The key crosses once. */
  connect(
    input: ComputerConnectorConnect,
  ): Promise<ConnectionReply<ComputerConnectorConnected>> {
    return this.command(
      "computer.connector.connect",
      input as unknown as Json,
      "ComputerConnectorConnect",
      "ComputerConnectorConnected",
    );
  }

  // Events of the host reach Go in the order they happened.
  signal(kind: ComputerConnectorSignal["kind"]): Promise<SettingsReply> {
    const sent = this.signals.then(() =>
      this.command(
        "computer.connector.signal",
        { kind },
        "ComputerConnectorSignal",
        "ComputerConnectorSignalled",
      ),
    );
    this.signals = sent;
    return sent;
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

  private async command<
    A extends
      | ComputerConnectorStarted
      | ComputerConnectorStopped
      | ComputerConnectorConnected
      | ComputerResumeSignalled
      | Readonly<{ status: "done" }>,
  >(
    method: string,
    body: Json,
    shape: string,
    answer: string,
    deadlineAt?: number,
  ): Promise<ConnectionReply<A>> {
    const left =
      deadlineAt === undefined
        ? answerMillis + ownerMillis
        : Math.max(0, deadlineAt - Date.now()) + graceMillis;
    const timeoutMs = Math.min(answerMillis, Math.round(left));
    const reply = await this.documents.ask<A>(
      method,
      body,
      { body: shape, answer },
      {
        effect: true,
        timeoutMs,
        waitMs: Math.max(0, Math.round(left) - timeoutMs),
      },
    );
    // What a lost answer left behind is read; nothing is asked again.
    if (reply.status === "unknown" && !this.gone())
      await Promise.all([this.read(), this.documents.refresh()]);
    return reply;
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
    const context = this.client.verifiedContext;
    if (
      !validate("Outcome", outcome) ||
      outcome.requestId !== id ||
      outcome.operationId !== undefined ||
      outcome.context.profileId !== context.profileId ||
      outcome.context.backendGeneration !== context.backendGeneration ||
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
      this.listener.report(report);
    }
    const sequence = BigInt(seen.sequence);
    if (sequence <= this.sequence) return false;
    this.sequence = sequence;
    this.shown = Object.freeze(seen);
    this.listener?.changed(this.shown);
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
