import { randomUUID } from "node:crypto";
import { BridgeError, RequestNotSentError, type Client } from "./client.ts";
import {
  validate,
  type ComputerSettingsPolicyResponse,
  type ComputerStopSettingsAck,
  type Json,
  type Outcome,
  type SettingsDocumentAnswer,
  type SettingsDocumentState,
  type SettingsDocumentStop,
} from "./wire.ts";

// The desktop's side of the settings document. Go is its only writer and the
// only judge of it: this asks for one change at a time, gets done, refused
// (nothing was written) or unknown, and shows whatever state Go answers or
// announces. A request is made once and never again.

export type SettingsReply = Readonly<{
  status: "done" | "refused" | "unknown";
  code?: string | undefined;
  /** A credential settlement found another durable document. */
  sourceChanged?: boolean | undefined;
  /** What a stopped document was published as. */
  receipt?: ComputerStopSettingsAck | undefined;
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

// Only a request that provably never left is a refusal.
const notSent = (error: unknown): boolean =>
  error instanceof RequestNotSentError ||
  (error instanceof BridgeError &&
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

  /** Clears the pending edit of an older delivery. */
  clear(operationId: string): Promise<SettingsReply> {
    return this.effect("clear", { operationId }, "SettingsDocumentOperation");
  }

  // Gives up the hold of a guarded edit. A release that did not run is sent
  // again after a pause, until it is or the core ends: it is idempotent, and a
  // hold left behind keeps an installed update out. The caller has the first
  // answer and does not wait for another.
  release(operationId: string): Promise<SettingsReply> {
    const send = (): Promise<SettingsReply> =>
      this.effect(
        "release",
        { operationId },
        "SettingsDocumentOperation",
        () => {
          void pause().then(() => {
            if (!this.stopRequested) void send();
          });
        },
      );
    return send();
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

  // unrun hears that the request was never written, or that every handler of
  // the core was taken.
  private async effect(
    method: string,
    body: Json,
    shape: string,
    unrun?: () => void,
  ): Promise<SettingsReply> {
    if (!validate(shape, body)) return refusedReply("SETTINGS_INPUT_INVALID");
    const id = randomUUID();
    const operationId = randomUUID();
    let outcome: Outcome;
    try {
      outcome = await this.client.request(
        `computer.settings.document.${method}`,
        body,
        { id, operationId, timeoutMs: changeMillis },
      );
    } catch (error) {
      if (error instanceof RequestNotSentError) unrun?.();
      return notSent(error)
        ? refusedReply("SETTINGS_UNAVAILABLE")
        : unknownReply;
    }
    if (!this.answers(outcome, id, operationId)) return unknownReply;
    // The core consumed this operation before: that says nothing was done by
    // this call, and nothing about the operation.
    if (outcome.code === "settings_document_repeated") return unknownReply;
    if (outcome.status === "refused")
      return refusedReply("SETTINGS_INPUT_INVALID");
    if (outcome.status === "unavailable") {
      if (outcome.code === "handler_backpressure") unrun?.();
      return refusedReply("SETTINGS_UNAVAILABLE");
    }
    if (
      outcome.status !== "ok" ||
      !validate("SettingsDocumentAnswer", outcome.data)
    )
      return unknownReply;
    const answer = outcome.data as unknown as SettingsDocumentAnswer;
    this.adopt(answer.state);
    return {
      status: answer.status as SettingsReply["status"],
      code: answer.code,
      sourceChanged: answer.sourceChanged,
      receipt: answer.receipt,
    };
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
