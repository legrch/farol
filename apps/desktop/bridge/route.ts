import { randomUUID } from "node:crypto";
import type {
  PageEnd,
  Replay,
  Settlement,
  TurnMention,
  Verdict,
} from "../provider/owner.ts";
import type { Client } from "./client.ts";
import { BridgeError } from "./errors.ts";
import {
  validate,
  type ChatRouteBegun,
  type ChatRouteCalled,
  type ChatRouteGranted,
  type ChatRouteHost,
  type ChatRouteDrained,
  type ChatRouteInspected,
  type ChatRouteLost,
  type ChatRouteNext,
  type ChatRouteOutput,
  type ChatRouteOutputRefusal,
  type ChatRouteReceived,
  type ChatRouteReport,
  type ChatRouteReported,
  type ChatRouteSettled,
  type ChatRouteStarted,
  type ChatRouteStop,
  type ChatRouteStopped,
  type ChatRouteSummary,
  type Json,
} from "./wire.ts";

/**
 * One call's answer. `refused` left nothing that is not proven. `lost` may have:
 * the call is never sent again, and apps/engine/modules/chat/desktop/route says what Go then
 * still holds. A turn code can be either: it is `lost` when the turn is refused
 * and its record or task write is not proven. `reason` says why a continuation
 * was refused.
 */
export type RouteAnswer<T> =
  | Readonly<{ status: "done"; value: T }>
  | Readonly<{ status: "refused"; code: string; reason?: string }>
  | Readonly<{ status: "lost"; code: string }>;

/** What the desktop saw of one Stop; Go decides what it means. */
export type RouteStopEvidence = ChatRouteStopped["evidence"];

export type RouteTurnCallbacks = Readonly<{
  // Called once for each Stop Go asks. Throwing answers `outcome_unknown`.
  stop(thread: string, epoch: number): Promise<RouteStopEvidence>;
  // A turn's lifetime passed or the owner closed: the response of the round
  // fails with the code and its pending call is rejected.
  ended(turn: number, round: number, code: string): void;
  // Go may have changed the task file, also with no call of this process out.
  tasksChanged(): void;
  // The channel is gone. Called once; nothing more is sent.
  lost(): void;
}>;

export type RouteTurnRequest = Readonly<{
  thread: string;
  key: string;
  binding: string;
  mentions: readonly TurnMention[];
}>;

type Host = Settlement["host"];

// The longest a Go method takes is inside this: a cancel gives up after 25s.
// The client ends itself on a missed answer, so nothing shorter is safe.
const ANSWER_MS = 30_000;

// The codes of a poll that Go or the client had no room to run, and the pauses
// before it is asked again: five tries in under two seconds.
const BUSY: readonly string[] = ["backpressure", "handler_backpressure"];
const PAUSES_MS = [100, 200, 400, 800];

const LOST = "route_turn_channel_lost";
const UNREADABLE = "route_turn_answer_unreadable";

// The IDs Farol issues. Go compares no other mention with anything, and a
// thread's history holds many, each call twice.
const CALL_ID = /^farol_call_[a-f0-9]{32}$/u;

function issued(mentions: readonly TurnMention[]): TurnMention[] {
  const calls = new Map<string, boolean>();
  for (const { id, call } of mentions) {
    if (CALL_ID.test(id)) calls.set(id, call || (calls.get(id) ?? false));
  }
  return [...calls].map(([id, call]) => ({ id, call }));
}

// Go counts in uint64; a value this process cannot hold is no answer.
function count(text: string): number {
  const value = Number(text);
  if (!Number.isSafeInteger(value)) throw new RangeError(UNREADABLE);
  return value;
}

function verdict(
  value: Readonly<{ host: string; code?: string | undefined }>,
): Verdict {
  if (value.host === "completed") return { kind: "completed" };
  if (value.code === undefined) throw new RangeError(UNREADABLE);
  return { kind: "failed", code: value.code };
}

function host(value: ChatRouteHost | ChatRouteSettled): Host {
  if (value.host === "waiting" || value.host === "ended") {
    return { kind: value.host };
  }
  return verdict(value);
}

/**
 * The desktop's side of the Route B turns Go decides: one method for each
 * chat.route method, exactly one request for each call, and one poll that hands
 * Go's questions to the callbacks.
 */
export class RouteTurnBridge {
  private dead = false;
  private stopped = false;
  private polling = false;
  // Ends the pause the poll is in, if it is in one.
  private wake = (): void => {};
  private loop: Promise<void> = Promise.resolve();
  // Go numbers its Stops in order and hands them out in that order, so the
  // highest one answered for says which are not new.
  private asked = 0;
  // The report of a turn that is still out: its settle waits for it.
  private readonly reports = new Map<number, Promise<unknown>>();

  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
    private readonly callbacks: RouteTurnCallbacks,
  ) {}

  /**
   * Polls Go until `close` or a failed poll. A poll that provably did not run is
   * asked again a few times. A second call does nothing.
   */
  poll(): Promise<void> {
    if (this.polling) return Promise.resolve();
    this.polling = true;
    return (this.loop = this.run());
  }

  private async run(): Promise<void> {
    let refused = 0;
    while (!this.stopped && !this.dead) {
      const answer = await this.send(
        "chat.route.next",
        "Empty",
        {},
        "ChatRouteNext",
        (data) => data as ChatRouteNext,
        false,
      );
      // An item that was handed out is taken, also after `close`.
      if (answer.status === "done") {
        try {
          this.take(answer.value);
          refused = 0;
          continue;
        } catch {
          // An item that cannot be read ends the channel like any other.
        }
      } else if (answer.status === "refused" && BUSY.includes(answer.code)) {
        const pause = PAUSES_MS[refused++];
        if (pause !== undefined) {
          if (!this.stopped) await this.pause(pause);
          continue;
        }
      }
      if (!this.stopped) this.end();
      break;
    }
    this.polling = false;
  }

  /** Ends the polling after the poll that is out, and resolves then. */
  close(): Promise<void> {
    this.stopped = true;
    this.wake();
    return this.loop;
  }

  private pause(ms: number): Promise<void> {
    return new Promise((resolve) => {
      const timer = setTimeout(resolve, ms);
      this.wake = () => {
        clearTimeout(timer);
        resolve();
      };
    });
  }

  receive(
    request: RouteTurnRequest,
  ): Promise<
    RouteAnswer<
      Readonly<{ turn: number; round: number; continuation: boolean }>
    >
  > {
    return this.send(
      "chat.route.receive",
      "ChatRouteReceive",
      {
        thread: request.thread,
        key: request.key,
        binding: request.binding,
        mentions: issued(request.mentions),
      },
      "ChatRouteReceived",
      (data) => {
        const value = data as ChatRouteReceived;
        return {
          turn: count(value.turn),
          round: count(value.round),
          continuation: value.continuation,
        };
      },
    );
  }

  admit(turn: number, intentSha256: string): Promise<RouteAnswer<null>> {
    return this.done("chat.route.admit", "ChatRouteAdmit", {
      turn: String(turn),
      intent: intentSha256,
    });
  }

  abandon(turn: number): Promise<RouteAnswer<null>> {
    return this.done("chat.route.abandon", "ChatRouteTurn", {
      turn: String(turn),
    });
  }

  begin(
    turn: number,
  ): Promise<RouteAnswer<Readonly<{ epoch: number; admission: string }>>> {
    return this.changing(
      this.send(
        "chat.route.begin",
        "ChatRouteTurn",
        { turn: String(turn) },
        "ChatRouteBegun",
        (data) => {
          const value = data as ChatRouteBegun;
          return { epoch: count(value.epoch), admission: value.admission };
        },
      ),
    );
  }

  start(turn: number): Promise<RouteAnswer<Readonly<{ epoch: number }>>> {
    return this.changing(
      this.send(
        "chat.route.start",
        "ChatRouteTurn",
        { turn: String(turn) },
        "ChatRouteStarted",
        (data) => ({ epoch: count((data as ChatRouteStarted).epoch) }),
      ),
    );
  }

  refuse(turn: number, code: string): Promise<RouteAnswer<Host>> {
    return this.changing(
      this.send(
        "chat.route.refuse",
        "ChatRouteRefuse",
        { turn: String(turn), code },
        "ChatRouteHost",
        (data) => host(data as ChatRouteHost),
      ),
    );
  }

  call(
    turn: number,
    request: string,
    digest: string,
  ): Promise<RouteAnswer<Readonly<{ callId: string }>>> {
    return this.send(
      "chat.route.call",
      "ChatRouteCall",
      { turn: String(turn), request, digest },
      "ChatRouteCalled",
      (data) => ({ callId: (data as ChatRouteCalled).callId }),
    );
  }

  /** `verdict` is set when the page had already ended. */
  output(
    turn: number,
    replay: Replay,
  ): Promise<
    RouteAnswer<
      Readonly<{ callId: string; round: number; verdict: Verdict | null }>
    >
  > {
    return this.send(
      "chat.route.output",
      "ChatRouteReplay",
      {
        turn: String(turn),
        key: replay.key,
        binding: replay.binding,
        unreadable: replay.unreadable,
        calls: replay.calls.map(({ id, digest }) => ({ id, digest })),
        outputs: replay.outputs.map(({ id, digest }) =>
          digest === null ? { id } : { id, digest },
        ),
      },
      "ChatRouteOutput",
      (data) => {
        const value = data as ChatRouteOutput;
        return {
          callId: value.callId,
          round: count(value.round),
          verdict:
            value.host === undefined
              ? null
              : verdict({ host: value.host, code: value.code }),
        };
      },
    );
  }

  finish(turn: number, round: number): Promise<RouteAnswer<null>> {
    return this.done("chat.route.finish", "ChatRouteRound", {
      turn: String(turn),
      round: String(round),
    });
  }

  deliver(turn: number, answer: boolean): Promise<RouteAnswer<null>> {
    return this.done("chat.route.deliver", "ChatRouteDeliver", {
      turn: String(turn),
      answer,
    });
  }

  break(turn: number): Promise<RouteAnswer<null>> {
    return this.done("chat.route.break", "ChatRouteTurn", {
      turn: String(turn),
    });
  }

  grant(
    turn: number,
    epoch: number,
  ): Promise<
    RouteAnswer<Readonly<{ permit: ChatRouteGranted["permit"]; grant: number }>>
  > {
    return this.send(
      "chat.route.grant",
      "ChatRouteGrant",
      { turn: String(turn), epoch: String(epoch) },
      "ChatRouteGranted",
      (data) => {
        const value = data as ChatRouteGranted;
        return { permit: value.permit, grant: count(value.grant) };
      },
    );
  }

  report(
    turn: number,
    epoch: number,
    grant: number,
    activation: ChatRouteReport["activation"],
  ): Promise<RouteAnswer<Readonly<{ accepted: boolean }>>> {
    const sent = this.send(
      "chat.route.report",
      "ChatRouteReport",
      {
        turn: String(turn),
        epoch: String(epoch),
        grant: String(grant),
        activation,
      },
      "ChatRouteReported",
      (data) => ({ accepted: (data as ChatRouteReported).accepted }),
    );
    this.reports.set(turn, sent);
    void sent.then(() => {
      if (this.reports.get(turn) === sent) this.reports.delete(turn);
    });
    return sent;
  }

  async settle(turn: number, page: PageEnd): Promise<RouteAnswer<Settlement>> {
    await this.reports.get(turn);
    return this.changing(
      this.send(
        "chat.route.settle",
        "ChatRouteSettle",
        {
          turn: String(turn),
          page: page.state,
          ...(page.code === null ? {} : { code: page.code }),
          matches: page.matches,
        },
        "ChatRouteSettled",
        (data) => {
          const value = data as ChatRouteSettled;
          return { acknowledge: value.acknowledge, host: host(value) };
        },
      ),
    );
  }

  lost(
    turn: number,
    round: number,
  ): Promise<
    RouteAnswer<
      Readonly<{ ended: boolean; code: string | null; callId: string | null }>
    >
  > {
    return this.changing(
      this.send(
        "chat.route.lost",
        "ChatRouteRound",
        { turn: String(turn), round: String(round) },
        "ChatRouteLost",
        (data) => {
          const value = data as ChatRouteLost;
          return {
            ended: value.ended,
            code: value.code ?? null,
            callId: value.callId ?? null,
          };
        },
      ),
    );
  }

  /** `outcome_unknown` also for a Stop that is still out: ask again to join. */
  cancel(
    thread: string,
    epoch: number,
  ): Promise<RouteAnswer<Readonly<{ stop: RouteStopEvidence }>>> {
    return this.changing(
      this.send(
        "chat.route.cancel",
        "ChatRouteCancel",
        { thread, epoch: String(epoch) },
        "ChatRouteCancelled",
        (data) => data as Readonly<{ stop: RouteStopEvidence }>,
      ),
    );
  }

  summarize(
    thread: string,
  ): Promise<RouteAnswer<Readonly<{ summary: number }>>> {
    return this.send(
      "chat.route.summarize",
      "ChatRouteThread",
      { thread },
      "ChatRouteSummary",
      (data) => ({ summary: count((data as ChatRouteSummary).summary) }),
    );
  }

  summarized(thread: string, summary: number): Promise<RouteAnswer<null>> {
    return this.done("chat.route.summarized", "ChatRouteSummarized", {
      thread,
      summary: String(summary),
    });
  }

  inspect(
    thread: string,
  ): Promise<
    RouteAnswer<Readonly<{ held: boolean; epoch: number; active: number }>>
  > {
    return this.send(
      "chat.route.inspect",
      "ChatRouteThread",
      { thread },
      "ChatRouteInspected",
      (data) => {
        const value = data as ChatRouteInspected;
        return {
          held: value.held,
          epoch: count(value.epoch),
          active: value.active,
        };
      },
      false,
    );
  }

  // `owing`: a write of a turn to the task registry is still to come.
  drain(): Promise<RouteAnswer<Readonly<{ owing: boolean }>>> {
    return this.send(
      "chat.route.drain",
      "Empty",
      {},
      "ChatRouteDrained",
      (data) => ({ owing: (data as ChatRouteDrained).owing }),
    );
  }

  private done(
    method: string,
    shape: string,
    body: Json,
  ): Promise<RouteAnswer<null>> {
    return this.send(method, shape, body, "Empty", () => null);
  }

  // The task file may have changed, whatever became of the answer: Go wrote it
  // without the task client seeing it.
  private async changing<T>(
    sent: Promise<RouteAnswer<T>>,
  ): Promise<RouteAnswer<T>> {
    const answer = await sent;
    this.tell(() => this.callbacks.tasksChanged());
    return answer;
  }

  // A callback that throws changes no answer and ends no poll.
  private tell(callback: () => void): void {
    try {
      callback();
    } catch {
      // The callback's owner reports its own failures.
    }
  }

  private take({ stop, ended, changed }: ChatRouteNext): void {
    if (stop !== undefined) {
      const request = count(stop.request);
      if (request > this.asked) {
        const epoch = count(stop.epoch);
        this.asked = request;
        void this.answer(stop, epoch);
      }
    }
    if (changed === true) this.tell(() => this.callbacks.tasksChanged());
    if (ended !== undefined) {
      const turn = count(ended.turn);
      const round = count(ended.round);
      this.tell(() => this.callbacks.ended(turn, round, ended.code));
      this.tell(() => this.callbacks.tasksChanged());
    }
  }

  private async answer(stop: ChatRouteStop, epoch: number): Promise<void> {
    let evidence: RouteStopEvidence;
    try {
      evidence = await this.callbacks.stop(stop.thread, epoch);
    } catch {
      evidence = "outcome_unknown";
    }
    const body = { request: stop.request, evidence };
    await this.done(
      "chat.route.stopped",
      "ChatRouteStopped",
      validate("ChatRouteStopped", body)
        ? body
        : { request: stop.request, evidence: "outcome_unknown" },
    );
  }

  private end(): void {
    if (this.dead) return;
    this.dead = true;
    this.tell(() => this.callbacks.lost());
  }

  private async send<T>(
    method: string,
    shape: string,
    body: Json,
    answerShape: string,
    parse: (data: unknown) => T,
    effect = true,
  ): Promise<RouteAnswer<T>> {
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
      if (outcome.status === "unknown") return { status: "lost", code };
      const data: unknown = outcome.data;
      return validate("ChatRouteOutputRefusal", data)
        ? {
            status: "refused",
            code,
            reason: (data as ChatRouteOutputRefusal).reason,
          }
        : { status: "refused", code };
    } catch (error) {
      if (error instanceof RangeError) {
        return { status: "lost", code: UNREADABLE };
      }
      // Every other state of the client's own error says nothing was sent or
      // nothing ran; a request it never sent is one of them.
      if (error instanceof BridgeError) {
        return error.state === "unknown"
          ? { status: "lost", code: error.code }
          : { status: "refused", code: error.code };
      }
      return { status: "lost", code: UNREADABLE };
    }
  }
}
