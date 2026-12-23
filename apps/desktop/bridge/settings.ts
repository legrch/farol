import { randomUUID } from "node:crypto";
import {
  BridgeError,
  ReadExpiredError,
  RequestNotSentError,
  type Client,
} from "./client.ts";
import {
  validate,
  type ComputerCustodyAnswer,
  type ComputerCustodyAttach,
  type ComputerCustodyAttempted,
  type ComputerCustodyClaim,
  type ComputerCustodyClear,
  type ComputerCustodyConfigure,
  type ComputerCustodyEvidence,
  type ComputerCustodyRecovery,
  type ComputerSettingsPolicyResponse,
  type ComputerStopSettingsAck,
  type Empty,
  type Json,
  type Outcome,
  type SettingsDocumentAnswer,
  type SettingsDocumentState,
  type SettingsDocumentStop,
} from "./wire.ts";

// The desktop's side of the settings document. Go is its only writer and the
// only judge of it: this asks for one change at a time, gets done, refused
// (nothing was written) or unknown, and shows whatever state Go answers or
// announces. A request is made once and never again. The connector key and the
// app verification are changes of that document which Go alone decides, so they
// are asked here too: the key crosses once, in the body of that one request,
// and is not kept.

export type SettingsReply = Readonly<{
  status: "done" | "refused" | "unknown";
  code?: string | undefined;
  /** What a stopped document was published as. */
  receipt?: ComputerStopSettingsAck | undefined;
}>;

/** The commands of Go's owner of the connector key, by their method. */
export type CustodyCalls = Readonly<{
  configure: ComputerCustodyConfigure;
  attempted: ComputerCustodyAttempted;
  claim: ComputerCustodyClaim;
  clear: ComputerCustodyClear;
  attach: ComputerCustodyAttach;
  settle: Empty;
}>;

export type CustodyReply = SettingsReply &
  Readonly<{
    /** Only where Go answered a key change: what it can still settle. */
    recovery?: ComputerCustodyRecovery | null;
    stored?: boolean | undefined;
    attempted?: boolean | undefined;
    evidence?: ComputerCustodyEvidence | undefined;
  }>;

const custodyShapes: Readonly<Record<keyof CustodyCalls, string>> = {
  configure: "ComputerCustodyConfigure",
  attempted: "ComputerCustodyAttempted",
  claim: "ComputerCustodyClaim",
  clear: "ComputerCustodyClear",
  attach: "ComputerCustodyAttach",
  settle: "Empty",
};
// The core consumed this operation before.
const repeated = new Set([
  "settings_document_repeated",
  "computer_custody_repeated",
]);

/** How a call without an owner's answer was lost. */
export type CallLoss = Readonly<{
  /** It provably never reached the owner. */
  unrun?: true;
  /** The core it was for is gone, with all that core held in memory. */
  gone?: true;
}>;

/** The part every owner's answer has. */
export type OwnerAnswer = Readonly<{
  status: string;
  code?: string;
  state?: SettingsDocumentState;
}>;

const changeMillis = 16000;
const waitMillis = 15000;
// A read the client could not write is asked again after this long.
const resendMillis = 100;
const refreshTries = 5;

const pause = () =>
  new Promise<void>((resolve) => setTimeout(resolve, resendMillis));

const refusedReply = (code: string): SettingsReply => ({
  status: "refused",
  code,
});
const unknownReply: SettingsReply = { status: "unknown" };

const lookMillis = 500;

// Only a request that provably never left is a refusal.
const notSent = (error: unknown): boolean =>
  error instanceof RequestNotSentError ||
  (error instanceof BridgeError &&
    !(error instanceof ReadExpiredError) &&
    (error.state === "refused" ||
      error.code === "handshake_required" ||
      (error.state === "unavailable" && error.code === "backend_unavailable")));

export class SettingsDocuments {
  private sequence = 0n;
  private latest: SettingsDocumentState | undefined;
  private show: ((state: SettingsDocumentState) => void) | undefined;
  private announced: (() => void) | undefined;
  private stateValue: "idle" | "running" | "stopped" | "unknown" = "idle";
  private loop: Promise<void> | undefined;
  private stopRequested = false;

  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
    /** What the owner's publication serves, at every newer state. */
    private readonly served: (state: SettingsDocumentState) => void,
  ) {}

  get state() {
    return this.stateValue;
  }

  /** Why Go shows no document, if its newest state shows none. */
  get fault(): string | undefined {
    return this.latest?.error;
  }

  // Shows every newer state from now on, the last one known first, and waits
  // for the writes Go makes on its own.
  follow(
    show: (state: SettingsDocumentState) => void,
    announced: () => void = () => {},
  ): void {
    if (this.show || this.stopRequested)
      throw new BridgeError("refused", "host_settings_store_unavailable");
    this.show = show;
    this.announced = announced;
    if (this.latest) show(this.latest);
    this.stateValue = "running";
    this.loop = this.wait();
  }

  // The core ends the wait when it retires; closing the client does otherwise.
  async stop(): Promise<void> {
    this.stopRequested = true;
    await this.loop;
    if (this.stateValue !== "unknown") this.stateValue = "stopped";
  }

  change(
    kind: string,
    now: string,
    input: string,
    revision?: number,
  ): Promise<SettingsReply> {
    return this.effect(
      "change",
      {
        kind,
        now,
        input,
        ...(revision === undefined ? {} : { revision: String(revision) }),
      },
      "SettingsDocumentChange",
    );
  }

  /** Serves the approval of the saved document anew. */
  publish(): Promise<SettingsReply> {
    return this.effect("publish", {}, "Empty");
  }

  stopped(input: SettingsDocumentStop): Promise<SettingsReply> {
    return this.effect(
      "stop",
      input as unknown as Json,
      "SettingsDocumentStop",
    );
  }

  /** One command of the connector key's owner, asked once. */
  async custody<Call extends keyof CustodyCalls>(
    call: Call,
    body: CustodyCalls[Call],
  ): Promise<CustodyReply> {
    const { status, code, answer } = await this.ask<ComputerCustodyAnswer>(
      `computer.custody.${call}`,
      body as unknown as Json,
      { body: custodyShapes[call], answer: "ComputerCustodyAnswer" },
      { effect: call !== "attempted", timeoutMs: changeMillis },
    );
    const reply = { status, ...(code === undefined ? {} : { code }) };
    if (!answer) return reply;
    return {
      ...reply,
      ...(call === "configure" ? { recovery: answer.recovery ?? null } : {}),
      stored: answer.stored,
      attempted: answer.attempted,
      evidence: answer.evidence,
    };
  }

  /** Reads what Go shows now, after another call during which Go wrote. */
  async refresh(): Promise<void> {
    for (let tries = 1; this.stateValue === "running"; tries += 1) {
      try {
        await this.next("0");
        return;
      } catch (error) {
        // The wait brings the same state.
        if (!(error instanceof RequestNotSentError) || tries === refreshTries)
          return;
        await pause();
      }
    }
  }

  private async effect(
    method: string,
    body: Json,
    shape: string,
  ): Promise<SettingsReply> {
    const { status, code, answer } = await this.ask<SettingsDocumentAnswer>(
      `computer.settings.document.${method}`,
      body,
      { body: shape, answer: "SettingsDocumentAnswer" },
      { effect: true, timeoutMs: changeMillis },
    );
    const reply = { status, ...(code === undefined ? {} : { code }) };
    return answer ? { ...reply, receipt: answer.receipt } : reply;
  }

  /**
   * One call of a Go owner that writes or reads over the settings document. It
   * is made once: refused means nothing was done, unknown that it may have
   * been. An answer that carries the document shows it before the caller reads
   * the settings again. A query changes nothing and takes no operation ID. An
   * owner that works to its own end is waited for past the client's longest
   * wait, for waitMs more, as long as its core lives.
   */
  async ask<A extends OwnerAnswer>(
    method: string,
    body: Json,
    shapes: Readonly<{ body: string; answer: string }>,
    call: Readonly<{ effect: boolean; timeoutMs: number; waitMs?: number }>,
  ): Promise<SettingsReply & CallLoss & Readonly<{ answer?: A }>> {
    if (!validate(shapes.body, body))
      return refusedReply("SETTINGS_INPUT_INVALID");
    const id = randomUUID();
    const operationId = call.effect ? randomUUID() : undefined;
    let outcome: Outcome;
    const options = {
      id,
      ...(operationId === undefined ? {} : { operationId }),
      timeoutMs: call.timeoutMs,
    };
    try {
      outcome = await (call.waitMs === undefined
        ? this.client.request(method, body, options)
        : this.patient(method, body, options, call.waitMs));
    } catch (error) {
      return {
        ...(notSent(error)
          ? { ...refusedReply("SETTINGS_UNAVAILABLE"), unrun: true as const }
          : unknownReply),
        ...(this.gone() ? { gone: true as const } : {}),
      };
    }
    if (!this.answers(outcome, id, operationId)) return unknownReply;
    // A repeated operation says that nothing was done by this call, and nothing
    // about the operation.
    if (outcome.code !== undefined && repeated.has(outcome.code))
      return unknownReply;
    if (outcome.status === "refused")
      return refusedReply("SETTINGS_INPUT_INVALID");
    if (outcome.status === "unavailable")
      return {
        ...refusedReply("SETTINGS_UNAVAILABLE"),
        // Every handler of the core was taken: the call did not run.
        ...(outcome.code === "handler_backpressure"
          ? { unrun: true as const }
          : {}),
      };
    if (outcome.status !== "ok" || !validate(shapes.answer, outcome.data))
      return unknownReply;
    const answer = outcome.data as unknown as A;
    if (answer.state) this.adopt(answer.state);
    return {
      status: answer.status as SettingsReply["status"],
      code: answer.code,
      answer,
    };
  }

  // The call that outlasted the client's wait is still the same one: its answer
  // is taken when it comes, and nothing is asked again.
  private patient(
    method: string,
    body: Json,
    options: Readonly<{ id: string; timeoutMs: number }>,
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

  private answers(outcome: Outcome, id: string, operationId?: string): boolean {
    const context = this.client.verifiedContext;
    return (
      validate("Outcome", outcome) &&
      outcome.requestId === id &&
      outcome.operationId === operationId &&
      outcome.context.profileId === context.profileId &&
      outcome.context.backendGeneration === context.backendGeneration
    );
  }

  // A state is applied only when it is newer than the one shown: a late answer
  // behind a newer notice changes nothing.
  private adopt(state: SettingsDocumentState): boolean {
    const sequence = BigInt(state.sequence);
    if (sequence <= this.sequence) return false;
    this.sequence = sequence;
    this.latest = state;
    this.served(state);
    this.show?.(state);
    return true;
  }

  // One read of the newest state after a sequence. It answers false once a
  // retiring core is waited for no longer, and throws on anything else.
  private async next(after: string): Promise<boolean> {
    const id = randomUUID();
    const outcome = await this.client.request(
      "computer.settings.document.next",
      { after, deadlineMillis: String(Date.now() + waitMillis - 1000) },
      { id, timeoutMs: waitMillis },
    );
    if (!this.answers(outcome, id))
      throw new BridgeError("unknown", "settings_document_crossed");
    if (outcome.code === "settings_document_quiet") return false;
    // Every handler of the core was taken: this read did not run.
    if (outcome.code === "handler_backpressure")
      throw new RequestNotSentError();
    if (
      outcome.status !== "ok" ||
      !validate("SettingsDocumentState", outcome.data)
    )
      throw new BridgeError("unknown", "settings_document_crossed");
    if (this.adopt(outcome.data as unknown as SettingsDocumentState))
      this.announced?.();
    return true;
  }

  // A request the client never wrote, being busy or full, is asked again: the
  // read is pure.
  private async wait(): Promise<void> {
    try {
      while (!this.stopRequested) {
        try {
          if (!(await this.next(String(this.sequence)))) break;
        } catch (error) {
          if (!(error instanceof RequestNotSentError)) throw error;
          await pause();
        }
      }
      this.stateValue = "stopped";
    } catch {
      // What was shown stays; the next answer or start shows what is saved.
      // Only the original wait's own answer is a clean end, also while
      // stopping.
      this.stateValue = "unknown";
    }
  }
}

/**
 * One original read of Go's settings and connector record rules. A rule's
 * refusal is an answer; anything else that is not an answer for exactly this
 * revision and this backend throws.
 */
export class SettingsPolicyBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  async decide(
    revision: number,
    facts: string,
    command: string,
  ): Promise<
    | Readonly<{ status: "answered"; patch: string }>
    | Readonly<{ status: "refused"; code: string }>
  > {
    const context = { ...this.client.verifiedContext };
    const body = { revision: String(revision), facts, command };
    if (!validate("ComputerSettingsPolicyRequest", body))
      throw new BridgeError("refused", "settings_policy_request_invalid");
    const id = randomUUID();
    const outcome = await this.client.request(
      "computer.settings.policy",
      body,
      {
        id,
      },
    );
    const current = this.client.verifiedContext;
    if (
      !validate("Outcome", outcome) ||
      outcome.requestId !== id ||
      outcome.context.backendGeneration !== context.backendGeneration ||
      current.backendGeneration !== context.backendGeneration
    )
      throw new BridgeError("unknown", "settings_policy_response_context");
    if (outcome.status === "refused" && outcome.code !== undefined)
      return { status: "refused", code: outcome.code };
    if (
      outcome.status !== "ok" ||
      !validate("ComputerSettingsPolicyResponse", outcome.data)
    )
      throw new BridgeError("unavailable", "settings_policy_unavailable");
    const answer = outcome.data as unknown as ComputerSettingsPolicyResponse;
    if (answer.revision !== body.revision)
      throw new BridgeError("unknown", "settings_policy_response_revision");
    return { status: "answered", patch: answer.patch };
  }
}
