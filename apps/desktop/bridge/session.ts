import { createHash, randomUUID } from "node:crypto";
import type { Client } from "./client.ts";
import { BridgeError } from "./errors.ts";
import {
  validate,
  type ChatSessionAnswer,
  type ChatSessionAsk,
  type ChatSessionCompacted,
  type ChatSessionConfirm,
  type ChatSessionConfirmed,
  type ChatSessionData,
  type ChatSessionDeleted,
  type ChatSessionDone,
  type ChatSessionDrained,
  type ChatSessionJob,
  type ChatSessionNext,
  type ChatSessionNote,
  type ChatSessionOpened,
  type ChatSessionPrepare,
  type ChatSessionPrepared,
  type ChatSessionRestored,
  type ChatSessionUpload,
  type ChatSessionView,
  type Json,
} from "./wire.ts";

/**
 * One call's answer. `refused` changed nothing. `lost` may have: the call is
 * never sent again, and what Go stored of it stays for a later observation.
 */
export type SessionAnswer<T> =
  | Readonly<{ status: "done"; value: T }>
  | Readonly<{ status: "refused"; code: string }>
  | Readonly<{ status: "lost"; code: string }>;

export type PageNote = Omit<ChatSessionNote, "ask">;

/** What the desktop says of one ask; a completed turn carries its output. */
export type ContextReply = Omit<ChatSessionAnswer, "ask" | "upload"> &
  Readonly<{
    // What the page wrote, and the checkpoint its history brought with it.
    output?: Readonly<{ output: string; checkpoint?: Json }>;
  }>;

export type ContextLink = Readonly<{
  // The kept history of the ask's original.
  history(): Promise<unknown[]>;
  // Records what a submit says before it goes on; only `true` lets it.
  note(turn: PageNote): Promise<boolean>;
}>;

export type ContextSessionCallbacks = Readonly<{
  // One page, fence or codec ask. Throwing answers that it failed.
  ask(ask: ChatSessionAsk, link: ContextLink): Promise<ContextReply>;
  // What a task shows of its context changed.
  view(view: ChatSessionView): void;
  // The channel is gone. Called once; nothing more is sent.
  lost(): void;
}>;

export type CompactionRequest = Readonly<{
  thread: string;
  turn: string;
  model: string;
  boundary: string;
  variant: "unary_replacement_history" | "streamed_compaction_item";
  history: readonly unknown[];
}>;

const ANSWER_MS = 30_000;
const BUSY: readonly string[] = ["backpressure", "handler_backpressure"];
const PAUSES_MS = [100, 200, 400, 800];
const PART_BYTES = 256 * 1_024;
export const UPLOAD_BYTES = 2 * 1_024 * 1_024;

const LOST = "context_session_channel_lost";
const UNREADABLE = "context_session_answer_unreadable";

/**
 * The desktop's side of the context owner in Go: one method for each
 * chat.session method, exactly one request for each call, and one poll that
 * hands Go's asks to the callbacks and its results to the calls waiting.
 */
export class ContextSessionBridge {
  private dead = false;
  private stopped = false;
  private polling = false;
  // The pauses under way, ended early by a close.
  private readonly pauses = new Set<() => void>();
  private loop: Promise<void> = Promise.resolve();
  // The calls whose job runs, and results that came before their job number.
  private readonly waiting = new Map<
    string,
    (done: ChatSessionDone | null) => void
  >();
  private readonly early = new Map<string, ChatSessionDone>();

  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
    private readonly callbacks: ContextSessionCallbacks,
  ) {}

  poll(): Promise<void> {
    if (this.polling) return Promise.resolve();
    this.polling = true;
    return (this.loop = this.run());
  }

  private async run(): Promise<void> {
    while (!this.stopped && !this.dead) {
      const answer = await this.send(
        "chat.session.next",
        "Empty",
        {},
        "ChatSessionNext",
        (data) => data as ChatSessionNext,
        false,
      );
      if (answer.status === "done") {
        this.take(answer.value);
        continue;
      }
      if (!this.stopped) this.end();
      break;
    }
    this.polling = false;
    // Nothing reads a result any more.
    this.abandon();
  }

  /** Ends the polling after the poll that is out, and resolves then. */
  close(): Promise<void> {
    this.stopped = true;
    for (const wake of this.pauses) wake();
    return this.loop;
  }

  private pause(ms: number): Promise<void> {
    return new Promise((resolve) => {
      const wake = (): void => {
        clearTimeout(timer);
        this.pauses.delete(wake);
        resolve();
      };
      const timer = setTimeout(wake, ms);
      this.pauses.add(wake);
    });
  }

  /** Names the profile whose contexts this launch owns; answers its limits. */
  open(
    owner: string,
    profile: string,
  ): Promise<SessionAnswer<ChatSessionOpened>> {
    return this.send(
      "chat.session.open",
      "ChatSessionOwner",
      { owner, profile },
      "ChatSessionOpened",
      (data) => data as ChatSessionOpened,
    );
  }

  async compact(
    request: CompactionRequest,
  ): Promise<SessionAnswer<ChatSessionCompacted>> {
    const upload = await this.upload(
      request.thread,
      JSON.stringify(request.history),
    );
    if (upload.status !== "done") return upload;
    return this.job(
      "chat.session.compact",
      "ChatSessionCompact",
      {
        thread: request.thread,
        turn: request.turn,
        model: request.model,
        boundary: request.boundary,
        variant: request.variant,
        upload: upload.value,
      },
      (done) => done.compacted,
    );
  }

  prepare(
    body: ChatSessionPrepare,
  ): Promise<SessionAnswer<ChatSessionPrepared>> {
    return this.job(
      "chat.session.prepare",
      "ChatSessionPrepare",
      body as unknown as Json,
      (done) => done.prepared,
    );
  }

  confirm(
    body: ChatSessionConfirm,
  ): Promise<SessionAnswer<ChatSessionConfirmed>> {
    return this.job(
      "chat.session.confirm",
      "ChatSessionConfirm",
      body as unknown as Json,
      (done) => done.confirmed,
    );
  }

  deliver(checkpoint: string): Promise<SessionAnswer<null>> {
    return this.done("chat.session.deliver", "ChatSessionDeliver", {
      checkpoint,
    });
  }

  restore(
    tasks: readonly string[],
    loaded: boolean,
    model: string,
  ): Promise<SessionAnswer<ChatSessionRestored>> {
    return this.job(
      "chat.session.restore",
      "ChatSessionRestore",
      { tasks: tasks.map((task) => ({ task })), loaded, model },
      (done) => done.restored,
    );
  }

  delete(
    task: string,
    model: string,
  ): Promise<SessionAnswer<ChatSessionDeleted>> {
    return this.job(
      "chat.session.delete",
      "ChatSessionDelete",
      { task, model },
      (done) => done.deleted,
    );
  }

  // Go starts no compaction from here on. `open`: a call is still running.
  drain(): Promise<SessionAnswer<ChatSessionDrained>> {
    return this.send(
      "chat.session.drain",
      "Empty",
      {},
      "ChatSessionDrained",
      (data) => data as ChatSessionDrained,
    );
  }

  private async upload(
    key: string,
    text: string,
  ): Promise<SessionAnswer<string>> {
    const bytes = Buffer.from(text, "utf8");
    if (bytes.length > UPLOAD_BYTES) {
      return { status: "refused", code: "context_upload_refused" };
    }
    const opened = await this.send(
      "chat.session.source.open",
      "ChatSessionSource",
      {
        key,
        length: bytes.length,
        sha256: createHash("sha256").update(bytes).digest("hex"),
      },
      "ChatSessionUpload",
      (data) => (data as ChatSessionUpload).upload,
    );
    if (opened.status !== "done") return opened;
    for (let index = 0; index * PART_BYTES < bytes.length; index += 1) {
      const sent = await this.done(
        "chat.session.source.part",
        "ChatSessionPart",
        {
          upload: opened.value,
          index,
          data: bytes
            .subarray(index * PART_BYTES, (index + 1) * PART_BYTES)
            .toString("base64"),
        },
      );
      if (sent.status !== "done") return sent;
    }
    return opened;
  }

  private async history(ask: ChatSessionAsk): Promise<unknown[]> {
    const length = ask.length ?? 0;
    const parts: Buffer[] = [];
    let read = 0;
    for (let index = 0; read < length; index += 1) {
      const answer = await this.send(
        "chat.session.source.read",
        "ChatSessionRead",
        { ask: ask.ask, index },
        "ChatSessionData",
        (data) => Buffer.from((data as ChatSessionData).data, "base64"),
        false,
      );
      if (answer.status !== "done" || answer.value.length === 0) {
        throw new Error(UNREADABLE);
      }
      parts.push(answer.value);
      read += answer.value.length;
    }
    const value: unknown = JSON.parse(Buffer.concat(parts).toString("utf8"));
    if (!Array.isArray(value)) throw new Error(UNREADABLE);
    return value;
  }

  private async job<T>(
    method: string,
    shape: string,
    body: Json,
    pick: (done: ChatSessionDone) => T | undefined,
  ): Promise<SessionAnswer<T>> {
    const started = await this.send(
      method,
      shape,
      body,
      "ChatSessionJob",
      (data) => (data as ChatSessionJob).job,
    );
    if (started.status !== "done") return started;
    const done = await new Promise<ChatSessionDone | null>((resolve) => {
      const arrived = this.early.get(started.value);
      this.early.delete(started.value);
      if (arrived) return resolve(arrived);
      if (this.dead || this.stopped) return resolve(null);
      this.waiting.set(started.value, resolve);
    });
    if (done === null) return { status: "lost", code: LOST };
    const value = done.failed ? undefined : pick(done);
    return value === undefined
      ? { status: "lost", code: "context_session_job_failed" }
      : { status: "done", value };
  }

  private abandon(): void {
    for (const resolve of this.waiting.values()) resolve(null);
    this.waiting.clear();
    this.early.clear();
  }

  private take({ ask, view, done }: ChatSessionNext): void {
    if (ask !== undefined) void this.answer(ask);
    if (view !== undefined) this.tell(() => this.callbacks.view(view));
    if (done !== undefined) {
      const resolve = this.waiting.get(done.job);
      this.waiting.delete(done.job);
      if (resolve) resolve(done);
      else this.early.set(done.job, done);
    }
  }

  private async answer(ask: ChatSessionAsk): Promise<void> {
    let body: ChatSessionAnswer;
    try {
      const { output, ...reply } = await this.callbacks.ask(ask, {
        history: () => this.history(ask),
        note: async (turn) =>
          (
            await this.done("chat.session.note", "ChatSessionNote", {
              ask: ask.ask,
              ...turn,
            })
          ).status === "done",
      });
      body = { ...reply, ask: ask.ask };
      if (output !== undefined) {
        const upload = await this.upload(
          `ask:${ask.ask}`,
          JSON.stringify(output),
        );
        if (upload.status !== "done") throw new Error(upload.code);
        body = { ...body, upload: upload.value };
      }
      if (!validate("ChatSessionAnswer", body)) throw new Error(UNREADABLE);
    } catch {
      body = { ask: ask.ask, failed: true };
    }
    const delivered = await this.done(
      "chat.session.answer",
      "ChatSessionAnswer",
      body as unknown as Json,
    );
    // Go waits on an answer it will never see unless the channel ends. One it
    // no longer waits for is refused as unknown to it, and ends nothing.
    if (
      delivered.status === "lost" ||
      (delivered.status === "refused" && BUSY.includes(delivered.code))
    ) {
      this.end();
    }
  }

  // A callback that throws changes no answer and ends no poll.
  private tell(callback: () => void): void {
    try {
      callback();
    } catch {
      // The callback's owner reports its own failures.
    }
  }

  private end(): void {
    if (this.dead) return;
    this.dead = true;
    // No result comes any more, and nothing more is polled: Go notices that.
    this.abandon();
    this.tell(() => this.callbacks.lost());
  }

  private done(
    method: string,
    shape: string,
    body: Json,
  ): Promise<SessionAnswer<null>> {
    return this.send(method, shape, body, "Empty", () => null);
  }

  // A call the server was too busy to take ran nothing: it is asked again after
  // each pause, the same call with the same body.
  private async send<T>(
    method: string,
    shape: string,
    body: Json,
    answerShape: string,
    parse: (data: unknown) => T,
    effect = true,
  ): Promise<SessionAnswer<T>> {
    for (let refused = 0; ; refused += 1) {
      const answer = await this.request(
        method,
        shape,
        body,
        answerShape,
        parse,
        effect,
      );
      const pause = PAUSES_MS[refused];
      if (
        answer.status !== "refused" ||
        !BUSY.includes(answer.code) ||
        pause === undefined ||
        this.stopped
      ) {
        return answer;
      }
      await this.pause(pause);
      // A close or a lost channel ends the pause: no request leaves after it.
      if (this.stopped || this.dead) return answer;
    }
  }

  private async request<T>(
    method: string,
    shape: string,
    body: Json,
    answerShape: string,
    parse: (data: unknown) => T,
    effect: boolean,
  ): Promise<SessionAnswer<T>> {
    if (this.dead) return { status: "lost", code: LOST };
    if (!validate(shape, body)) {
      return { status: "refused", code: "invalid_request" };
    }
    try {
      const context = this.client.verifiedContext;
      const id = randomUUID();
      const operationId = effect ? randomUUID() : undefined;
      const outcome = await this.client.request(method, body, {
        id,
        ...(operationId === undefined ? {} : { operationId }),
        timeoutMs: ANSWER_MS,
      });
      if (
        outcome.requestId !== id ||
        outcome.operationId !== operationId ||
        outcome.context.profileId !== context.profileId ||
        outcome.context.backendGeneration !== context.backendGeneration
      ) {
        return { status: "lost", code: UNREADABLE };
      }
      if (outcome.status === "ok") {
        return validate(answerShape, outcome.data)
          ? { status: "done", value: parse(outcome.data) }
          : { status: "lost", code: UNREADABLE };
      }
      const code = outcome.code ?? UNREADABLE;
      return outcome.status === "unknown"
        ? { status: "lost", code }
        : { status: "refused", code };
    } catch (error) {
      // Every other state of the client's own error says nothing was sent or
      // nothing ran.
      if (error instanceof BridgeError) {
        return error.state === "unknown"
          ? { status: "lost", code: error.code }
          : { status: "refused", code: error.code };
      }
      return { status: "lost", code: UNREADABLE };
    }
  }
}
