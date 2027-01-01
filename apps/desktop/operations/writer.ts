import { z } from "zod";
import { BridgeError, RequestNotSentError } from "../engine/bridge/errors";
import type { Json, Outcome } from "../engine/bridge/wire";
import { OperationsBuffer, type Labels, type Counters } from "./buffer";

/** The Go core, which alone reads and writes the operations log. */
export type OperationsLink = Readonly<{
  request: (
    method: string,
    body: Json,
    options?: { timeoutMs?: number },
  ) => Promise<Outcome>;
}>;

// Losing a log call that records something ends the client (bridge/client.ts), so
// each gets as long as the client allows anything.
const callMs = 30000;
const flushReceipt = z.object({ saved: z.boolean(), drained: z.boolean() });
// How soon a request that was not taken is asked again while a caller waits.
const retakeMs = 25;

/** Nothing was sent: this process had no room for the request, or no core
 * takes it. Asking again cannot repeat anything. */
const neverSent = (error: unknown) =>
  error instanceof RequestNotSentError ||
  (error instanceof BridgeError && error.state === "unavailable");

/** The pipe refused the request before any handler ran. */
const untaken = (outcome: Outcome) =>
  outcome.status === "unavailable" &&
  (outcome.code === "handler_backpressure" ||
    outcome.code === "capability_unavailable");

export async function within<T>(
  work: Promise<T>,
  deadlineMs: number,
  late: T,
): Promise<T> {
  let timer: NodeJS.Timeout | undefined;
  try {
    return await Promise.race([
      work,
      new Promise<T>((resolve) => {
        timer = setTimeout(() => resolve(late), Math.max(0, deadlineMs));
      }),
    ]);
  } finally {
    clearTimeout(timer);
  }
}

/** One sender per store, shared by scheduled writes and explicit flushes. */
export class OperationsWriter {
  readonly buffer: OperationsBuffer;
  private sending: Promise<boolean> | undefined;
  private scheduled: NodeJS.Immediate | undefined;
  private retry: NodeJS.Timeout | undefined;
  private final: Promise<boolean> | undefined;
  constructor(
    readonly link: () => OperationsLink | null | undefined,
    now: () => number,
    queueLimit: number,
    queueByteLimit: number,
    private readonly retryMs: number,
  ) {
    this.buffer = new OperationsBuffer(now, queueLimit, queueByteLimit, () =>
      this.schedule(),
    );
  }
  call(method: string, body: Json): Promise<Outcome> {
    const link = this.link();
    return link
      ? link.request(method, body, { timeoutMs: callMs })
      : Promise.reject(new BridgeError("unavailable", "backend_unavailable"));
  }
  private schedule(): void {
    if (this.sending || this.scheduled || this.retry || this.buffer.closed)
      return;
    this.scheduled = setImmediate(() => {
      this.scheduled = undefined;
      void this.send();
    });
  }
  private idle(): void {
    if (this.scheduled) clearImmediate(this.scheduled);
    clearTimeout(this.retry);
    this.scheduled = this.retry = undefined;
  }
  /** Sends what waits, in order. False means that nothing takes it now. */
  send(): Promise<boolean> {
    this.idle();
    this.sending ??= this.drain()
      .catch(() => false)
      .then((taken) => {
        this.sending = undefined;
        if (this.buffer.unsent && taken) this.schedule();
        else if (this.buffer.unsent && !this.buffer.closed) {
          // Entries wait in the queue, within its bounds.
          this.retry = setTimeout(() => {
            this.retry = undefined;
            void this.send();
          }, this.retryMs);
          this.retry.unref();
        }
        return taken;
      });
    return this.sending;
  }
  private async drain(): Promise<boolean> {
    while (this.buffer.unsent) {
      if (!this.link()) return false;
      const labels = this.buffer.nextLabels();
      if (!(await (labels ? this.sendLabels(labels) : this.sendBatch())))
        return false;
    }
    return true;
  }
  private async sendLabels(labels: Labels): Promise<boolean> {
    let outcome: Outcome | undefined;
    try {
      outcome = await this.call("operation.log.labels", {
        workspaces: labels.map(({ workspaceId, label }) => ({
          id: workspaceId,
          label,
        })),
      });
    } catch {
      // Asked again below: telling the names twice changes nothing.
    }
    return this.buffer.finishLabels(outcome);
  }
  private async sendBatch(): Promise<boolean> {
    const { batch, diagnostics } = this.buffer.beginBatch();
    if (!batch.length && !diagnostics) return true;
    let outcome: Outcome | undefined;
    let sent = true;
    try {
      outcome = await this.call("operation.log.append", {
        writer: this.buffer.writerId,
        ...(diagnostics ? { diagnostics } : {}),
        entries: batch.map(({ item }) => item) as unknown as Json[],
      });
    } catch (error) {
      sent = !neverSent(error);
    }
    const taken = sent && !(outcome && untaken(outcome));
    return this.buffer.finishBatch(batch, diagnostics, outcome, taken);
  }
  /** Waits before another attempt; false once the deadline leaves no time. */
  private async again(until: number): Promise<boolean> {
    if (performance.now() + retakeMs >= until) return false;
    await new Promise((resolve) => setTimeout(resolve, retakeMs));
    return true;
  }
  /** One request a caller waits for: while it is provably not taken it is asked
   * again until the deadline. Undefined confirms nothing. */
  async ask(
    method: string,
    body: () => Json,
    until: number,
  ): Promise<Outcome | undefined> {
    for (;;) {
      try {
        const outcome = await this.call(method, body());
        if (!untaken(outcome)) return outcome;
      } catch (error) {
        if (!neverSent(error)) return undefined;
      }
      if (!this.link() || !(await this.again(until))) return undefined;
    }
  }
  /** Sends what waits and has the log owner store this writer's counts. */
  private async settleAll(closing: boolean, until: number): Promise<boolean> {
    const before = this.buffer.failures();
    // Left only when, in one look after every wait, no batch is being sent and
    // nothing waits: another waiter may have begun one meanwhile.
    for (;;) {
      if (this.sending) await this.sending;
      else if (!this.buffer.unsent) break;
      else if (
        !(await this.send()) &&
        !(this.link() && (await this.again(until)))
      )
        return false;
    }
    if (!this.link()) return this.buffer.failures() === before;
    let sent: Counters | undefined;
    const outcome = await this.ask(
      "operation.log.flush",
      () => {
        sent = this.buffer.unsaved();
        return {
          writer: this.buffer.writerId,
          ...(sent ? { diagnostics: sent } : {}),
          ...(closing ? { closing: true } : {}),
        };
      },
      until,
    );
    if (outcome?.status !== "ok") return false;
    const answer = flushReceipt.safeParse(outcome.data).data;
    if (!answer) return false;
    if (sent && answer.saved) this.buffer.confirm(sent);
    return answer.saved && answer.drained && this.buffer.failures() === before;
  }
  /** A referenced deadline bounds Quit even if an answer never arrives. */
  async flush(deadlineMs = 250): Promise<boolean> {
    const until = performance.now() + deadlineMs;
    return within(this.settleAll(false, until), deadlineMs, false);
  }
  /** The last flush of this process, taken once: a later call gets the same
   * answer. What is recorded after it is lost. */
  shutdown(deadlineMs = 250): Promise<boolean> {
    if (!this.final) {
      const until = performance.now() + deadlineMs;
      this.final = within(this.settleAll(true, until), deadlineMs, false);
      this.buffer.closed = true;
      this.idle();
    }
    return this.final;
  }
}
