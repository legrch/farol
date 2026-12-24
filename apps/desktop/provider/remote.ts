import type {
  RouteAnswer,
  RouteStopEvidence,
  RouteTurnBridge,
  RouteTurnCallbacks,
} from "../bridge/route.ts";
import type { SendGrant } from "../chat/conversation.ts";
import type {
  AdmissionRefusal,
  OutputRefusal,
  Receipt,
  RoundRef,
  RouteTurnOwner,
  Settlement,
  TurnRef,
} from "./owner.ts";

// The turn owner in another process: Go decides, over the route turn bridge.
// What stays here is only what has to be answered at once or what the other side
// cannot see: which threads are held, which response and which epoch each turn
// is on, and the codes the wire takes.
//
// A lost answer is thrown, never turned into a refusal, and its call is never
// sent again, also not by a later step of the same turn.

export type RouteTurnLink = Pick<
  RouteTurnBridge,
  | "poll"
  | "receive"
  | "admit"
  | "abandon"
  | "begin"
  | "start"
  | "refuse"
  | "call"
  | "output"
  | "finish"
  | "deliver"
  | "break"
  | "grant"
  | "report"
  | "settle"
  | "lost"
  | "summarize"
  | "summarized"
  | "cancel"
  | "drain"
>;

/** `unavailable`: the Cancel certainly did not run. */
export type RouteCancellation = RouteStopEvidence | "unavailable";

export type RemoteTurnOwner = RouteTurnOwner &
  Readonly<{
    // The turn a thread is on, answered at once: none, one that Go has not yet
    // answered the claim or the start of, or the epoch of a started one.
    turn(thread: string): "none" | "admitting" | number;
    // Go's `Cancel` of a started turn: it asks the page and writes the task.
    cancel(thread: string, epoch: number): Promise<RouteCancellation>;
    // Another process decides from here on, and this one never answers again:
    // the host side of every turn ends as unknown and no Send is permitted.
    // What still runs on a page is the caller's to wait for.
    retire(): void;
  }>;

export type RouteTurnDesktop = Readonly<{
  // Cancels the page turn the owner numbered `epoch` on the thread's page, and
  // answers within the bound.
  stop(
    thread: string,
    epoch: number,
    bound: AbortSignal,
  ): Promise<RouteStopEvidence>;
  // The owner may have changed the task file.
  tasksChanged(): void;
}>;

// Past the longest Cancel of a page and before the 150s after which Go gives up
// on its Stop.
const STOP_MS = 140_000;

// The words the wire takes as a turn code. Every other code is the transport's.
const CODE = /^[A-Z][A-Z0-9_]{0,127}$/u;
const CLOSED = "route_turn_closed";

// The transport's words for a call it had no room to run, and the pauses before
// that call is asked again: five tries in under two seconds.
const BUSY: readonly string[] = ["backpressure", "handler_backpressure"];
const PAUSES_MS = [100, 200, 400, 800];

const UNKNOWN = "FAROL_TURN_STATE_UNKNOWN";
const INVALID = "FAROL_TURN_STATE_INVALID";

type ReceiptRefusal = Extract<Receipt, { kind: "refused" }>["code"];

const RECEIPTS: readonly ReceiptRefusal[] = [
  "FAROL_CONTINUATION_REQUIRED",
  "FAROL_CONTINUATION_FOREIGN",
  "FAROL_CONTINUATION_NOT_FOUND",
  "FAROL_PROVIDER_BUSY",
  "FAROL_PROVIDER_CLOSED",
  "FAROL_TURN_STATE_INVALID",
  "TASK_STATE_UNAVAILABLE",
];

const ADMISSIONS: readonly AdmissionRefusal[] = [
  "FAROL_TURN_ALREADY_SUBMITTED",
  "FAROL_TURN_INTENT_CONFLICT",
  "FAROL_TURN_STATE_UNKNOWN",
  "FAROL_TURN_JOURNAL_UNAVAILABLE",
  "FAROL_TURN_STATE_INVALID",
  "FAROL_PROVIDER_CLOSED",
];

const OUTPUTS: readonly OutputRefusal[] = [
  "FAROL_CONTINUATION_STATE_INVALID",
  "FAROL_CONTINUATION_IDENTITY_INVALID",
  "FAROL_CONTINUATION_BINDING_INVALID",
  "FAROL_CONTINUATION_INPUT_INVALID",
  "FAROL_CONTINUATION_CARDINALITY_INVALID",
  "FAROL_CONTINUATION_CALL_INVALID",
  "FAROL_CONTINUATION_OUTPUT_INVALID",
  "FAROL_CONTINUATION_REPLAY_INVALID",
];

function known<T extends string>(
  words: readonly T[],
  code: string | undefined,
  otherwise: T,
): T {
  return words.find((word) => word === code) ?? otherwise;
}

export const lost = () => new Error(UNKNOWN);

// The value of an answer that has to be there: without it the step is lost.
function done<T>(answer: RouteAnswer<T>): T {
  if (answer.status !== "done") throw lost();
  return answer.value;
}

// For the calls that end or free something. One refused for want of room ran
// nothing and is asked again; a lost answer and a refusal of Go never are. A
// call that did not run has no answer to read, so it is lost. The first try
// leaves in the step of the caller.
async function freeing<T>(
  ask: () => Promise<RouteAnswer<T>>,
): Promise<RouteAnswer<T>> {
  for (let attempt = 0; ; attempt += 1) {
    const answer = await ask();
    if (answer.status !== "refused" || CODE.test(answer.code)) return answer;
    const pause = PAUSES_MS[attempt];
    if (pause === undefined || !BUSY.includes(answer.code)) throw lost();
    await new Promise<void>((resolve) => setTimeout(resolve, pause));
  }
}

type Turn = {
  thread: string;
  // Ends this turn's share of its thread's hold.
  unhold: () => void;
  round: RoundRef;
  // How far Go is known or may have come. `over`: it proved the turn gone,
  // under `code`. `refusing` and `settling` are set as that call leaves, so
  // that no later step sends it again.
  stage:
    | "admitted"
    | "claiming"
    | "claimed"
    | "refusing"
    | "started"
    | "settling"
    | "over"
    | "returned";
  code: string;
  // The host side ended.
  ended: boolean;
  // Go's number of the turn, once it is claimed.
  epoch: number;
  // Go proved that it holds nothing of the turn, which is kept only so that no
  // later step sends anything.
  dropped: boolean;
};

export function remoteOwner(
  options: Readonly<{
    connect(callbacks: RouteTurnCallbacks): RouteTurnLink;
    desktop: RouteTurnDesktop;
    stopMs?: number;
  }>,
): RemoteTurnOwner {
  const { desktop, stopMs = STOP_MS } = options;
  const turns = new Map<TurnRef, Turn>();
  const holds = new Map<string, Set<symbol>>();
  const summaries = new Map<
    string,
    // `released`: its `summarized` has left.
    { summary: number; released: boolean; unhold: () => void }
  >();
  // The latest epoch each thread was given, and every thread asked about.
  const epochs = new Map<string, number>();
  // The epoch of each thread whose Cancel lost its answer: a click may have run,
  // so it is not asked for that turn again.
  const unanswered = new Map<string, number>();
  const seen = new Set<string>();
  let gone = false;
  let listener: (turn: TurnRef, round: RoundRef, code: string) => void = () =>
    undefined;

  // Held from before the request leaves; only an answer that proves the hold is
  // gone releases it.
  const hold = (thread: string): (() => void) => {
    const token = Symbol();
    const held = holds.get(thread) ?? new Set();
    holds.set(thread, held.add(token));
    seen.add(thread);
    return () => {
      held.delete(token);
      if (held.size === 0 && holds.get(thread) === held) holds.delete(thread);
    };
  };

  const forget = (ref: TurnRef, turn: Turn) => {
    turn.unhold();
    turns.delete(ref);
  };
  const over = (turn: Turn, code: string) => {
    turn.stage = "over";
    turn.code = code;
    turn.unhold();
  };
  const drop = (turn: Turn) => {
    turn.dropped = true;
    turn.unhold();
  };

  const stop = async (
    thread: string,
    epoch: number,
  ): Promise<RouteStopEvidence> => {
    const latest = epochs.get(thread);
    if (latest === undefined) {
      return seen.has(thread) ? "outcome_unknown" : "not_running";
    }
    // A turn whose number this process has not heard.
    if (epoch > latest) return "outcome_unknown";
    const bound = AbortSignal.timeout(stopMs);
    return Promise.race([
      desktop
        .stop(thread, epoch, bound)
        .catch(() => "outcome_unknown" as const),
      new Promise<RouteStopEvidence>((resolve) =>
        bound.addEventListener("abort", () => resolve("outcome_unknown"), {
          once: true,
        }),
      ),
    ]);
  };

  const link = options.connect({
    stop,
    ended: (ref, round, code) => {
      const turn = turns.get(ref);
      if (!turn) return;
      turn.ended = true;
      // No page was asked for it: nothing is left to hold.
      if (turn.stage === "admitted") forget(ref, turn);
      listener(ref, round, code);
    },
    tasksChanged: () => desktop.tasksChanged(),
    lost: () => {
      gone = true;
    },
  });
  void link.poll();

  // Go's `Lost`. It frees a turn that never reached a page.
  const leave = async (ref: TurnRef, turn: Turn, round = turn.round) => {
    turn.ended = true;
    const answer = await freeing(() => link.lost(ref, round));
    if (
      answer.status === "done" &&
      answer.value.ended &&
      turn.stage === "admitted"
    ) {
      forget(ref, turn);
    }
    return answer;
  };

  const sends = (ref: TurnRef, epoch: number): SendGrant => ({
    ask: async () => {
      if (gone) return { kind: "lost" };
      const answer = await link.grant(ref, epoch);
      // A permit answered after the channel went is not used: nothing could
      // report its press.
      if (gone || answer.status === "lost") return { kind: "lost" };
      if (answer.status !== "done" || answer.value.permit !== "granted") {
        return { kind: "refused" };
      }
      const { grant } = answer.value;
      return {
        kind: "go",
        report: async (activation) => {
          const taken = await link.report(ref, epoch, grant, activation);
          return taken.status === "done" && taken.value.accepted;
        },
      };
    },
  });

  return {
    receive: async (request) => {
      // Nothing can be sent: the request holds nothing.
      if (gone) throw lost();
      const unhold = hold(request.thread);
      const answer = await link.receive(request);
      if (answer.status === "lost") throw lost();
      if (answer.status === "refused") {
        unhold();
        return {
          kind: "refused",
          code: known(
            RECEIPTS,
            answer.code,
            answer.code === CLOSED
              ? "FAROL_PROVIDER_CLOSED"
              : answer.code === "backpressure"
                ? "FAROL_PROVIDER_BUSY"
                : INVALID,
          ),
        };
      }
      const { turn, round, continuation } = answer.value;
      if (continuation) {
        unhold();
        return { kind: "continuation", turn };
      }
      turns.set(turn, {
        thread: request.thread,
        unhold,
        round,
        stage: "admitted",
        code: "",
        ended: false,
        epoch: 0,
        dropped: false,
      });
      return { kind: "new", turn, round };
    },

    admit: async (ref, intentSha256) => {
      const turn = turns.get(ref);
      if (!turn) return { kind: "refused", code: INVALID };
      const answer = await link.admit(ref, intentSha256);
      if (answer.status === "done") return { kind: "admitted" };
      if (answer.status === "lost") {
        // Unknown under a turn code: Go holds nothing of the turn.
        if (CODE.test(answer.code)) forget(ref, turn);
        throw lost();
      }
      if (CODE.test(answer.code)) {
        forget(ref, turn);
      } else {
        // The call never ran, so the reservation is still there. One that
        // cannot be abandoned keeps its hold.
        void freeing(() => link.abandon(ref)).then(
          (abandoned) => {
            if (abandoned.status === "done") forget(ref, turn);
          },
          () => undefined,
        );
      }
      return {
        kind: "refused",
        code: known(
          ADMISSIONS,
          answer.code,
          answer.code === CLOSED ? "FAROL_PROVIDER_CLOSED" : INVALID,
        ),
      };
    },

    abandon: async (ref) => {
      const turn = turns.get(ref);
      const answer = await freeing(() => link.abandon(ref));
      if (answer.status === "lost") throw lost();
      if (answer.status === "done" && turn) forget(ref, turn);
    },

    claim: async (ref) => {
      const turn = turns.get(ref);
      if (!turn) return { kind: "refused", code: INVALID };
      turn.stage = "claiming";
      const answer = await link.begin(ref);
      if (answer.status === "lost") {
        if (CODE.test(answer.code)) drop(turn);
        throw lost();
      }
      if (answer.status === "refused") {
        const code = CODE.test(answer.code)
          ? answer.code
          : answer.code === CLOSED
            ? "FAROL_PROVIDER_CLOSED"
            : INVALID;
        // The turn never runs. A Go refusal has dropped it; a transport one ran
        // nothing, so it is still admitted and ends here.
        if (CODE.test(answer.code)) forget(ref, turn);
        else {
          turn.stage = "admitted";
          void leave(ref, turn).catch(() => undefined);
        }
        return { kind: "refused", code };
      }
      const { epoch, admission } = answer.value;
      turn.stage = "claimed";
      turn.epoch = epoch;
      epochs.set(turn.thread, epoch);
      return { kind: "claimed", epoch, admission };
    },

    start: async (ref) => {
      const turn = turns.get(ref);
      // Only a claimed turn may start: one being refused is not started too.
      if (turn?.stage !== "claimed") return { kind: "refused", code: INVALID };
      const answer = await link.start(ref);
      if (answer.status === "lost") {
        // It may have started: settle asks Go. Under a turn code it did not.
        if (CODE.test(answer.code)) over(turn, UNKNOWN);
        else turn.stage = "started";
        throw lost();
      }
      if (answer.status === "refused") {
        const code = CODE.test(answer.code) ? answer.code : INVALID;
        if (CODE.test(answer.code)) over(turn, code);
        return { kind: "refused", code };
      }
      const { epoch } = answer.value;
      turn.stage = "started";
      turn.epoch = epoch;
      epochs.set(turn.thread, epoch);
      return { kind: "started", epoch, sends: sends(ref, epoch) };
    },

    refuse: async (ref, code) => {
      const turn = turns.get(ref);
      if (turn) turn.stage = "refusing";
      const under = CODE.test(code) ? code : "TASK_ROUTE_UNAVAILABLE";
      const answer = await freeing(() => link.refuse(ref, under));
      if (answer.status === "lost") {
        // Unknown under a turn code: Go holds nothing of the turn.
        if (turn && CODE.test(answer.code)) drop(turn);
        throw lost();
      }
      if (answer.status === "refused") return { kind: "ended" };
      if (turn) forget(ref, turn);
      return answer.value;
    },

    call: async (ref, issue) => {
      const answer = await link.call(ref, issue.entropy, issue.digest);
      if (answer.status === "lost") throw lost();
      if (answer.status === "done") {
        return { kind: "issued", callId: answer.value.callId };
      }
      return {
        kind: "refused",
        code:
          answer.code === "FAROL_PROVIDER_STREAM_INVALID"
            ? "FAROL_PROVIDER_STREAM_INVALID"
            : "FAROL_TOOL_CALL_STATE_INVALID",
      };
    },

    output: async (ref, replay) => {
      const answer = await link.output(ref, replay);
      if (answer.status === "lost") throw lost();
      if (answer.status === "refused") {
        return {
          kind: "refused",
          reason: known(
            OUTPUTS,
            answer.reason,
            "FAROL_CONTINUATION_STATE_INVALID",
          ),
        };
      }
      const { callId, round, verdict } = answer.value;
      const turn = turns.get(ref);
      if (turn) {
        turn.round = round;
        // The page had ended and this was what Go still waited for.
        if (verdict) forget(ref, turn);
      }
      return { kind: "accepted", callId, round, verdict };
    },

    deliver: async (ref, answered) => {
      const answer = await link.deliver(ref, answered);
      if (answer.status === "lost") throw lost();
      return answer.status === "done" ? "delivered" : "broken";
    },

    broken: async (ref) => {
      const answer = await link.break(ref);
      if (answer.status === "lost") throw lost();
    },

    settle: async (ref, page) => {
      const turn = turns.get(ref);
      const ended: Settlement = {
        acknowledge: false,
        host: { kind: "ended" },
      };
      if (!turn) return ended;
      const code =
        page.code !== null && CODE.test(page.code)
          ? page.code
          : "FAROL_PROVIDER_RESULT_INVALID";
      const failed = (under: string): Settlement =>
        turn.ended
          ? ended
          : { acknowledge: false, host: { kind: "failed", code: under } };
      switch (turn.stage) {
        case "over":
          forget(ref, turn);
          return failed(turn.code);
        case "admitted": {
          // Its `lost` has left already and freed nothing.
          if (turn.ended) throw lost();
          // Go settles only a started turn: one no page was asked for ends
          // as a lost host, which releases its record.
          const answer = failed(code);
          turn.stage = "settling";
          // Marked before it leaves: the host's end or a close beside it
          // sends no second one.
          turn.ended = true;
          done(await freeing(() => link.lost(ref, turn.round)));
          forget(ref, turn);
          return answer;
        }
        case "claiming":
        case "refusing":
        case "settling":
        case "returned":
          // What Go made of the earlier call is not known, or it has answered
          // already: nothing more is sent, and the thread stays held unless an
          // answer proved otherwise.
          throw lost();
        case "claimed": {
          // Claimed and never started: no page ran for it.
          turn.stage = "settling";
          const answer = await freeing(() => link.refuse(ref, code));
          if (answer.status === "lost" && CODE.test(answer.code)) {
            drop(turn);
          }
          const host = done(answer);
          forget(ref, turn);
          return { acknowledge: false, host };
        }
        case "started": {
          turn.stage = "settling";
          const end = { ...page, code: page.code === null ? null : code };
          const settlement = done(await freeing(() => link.settle(ref, end)));
          turn.unhold();
          // With a call pending Go still waits for its output.
          if (settlement.host.kind === "waiting") turn.stage = "returned";
          else turns.delete(ref);
          return settlement;
        }
      }
    },

    finish: async (ref, round) => {
      if (round === undefined) return;
      const answer = await link.finish(ref, round);
      if (answer.status === "lost") throw lost();
    },

    end: async (ref, _cause, round) => {
      const turn = turns.get(ref);
      if (!turn || turn.ended || turn.stage === "over") return;
      const answer = await leave(ref, turn, round);
      // Its page returned and only its call was still open.
      if (answer.status === "done" && turn.stage === "returned") {
        turns.delete(ref);
      }
      if (answer.status === "lost") throw lost();
    },

    // Every request leaves in this step: a caller that closes its connections
    // next has told Go first. A response already written is not ended here; Go's
    // own close ends those.
    close: async () => {
      const asked: Promise<RouteAnswer<unknown>>[] = [link.drain()];
      for (const [ref, turn] of turns) {
        if (!turn.ended && turn.stage !== "over") {
          asked.push(leave(ref, turn));
        }
      }
      const answers = await Promise.allSettled(asked);
      const unheard = answers.some(
        (answer) =>
          answer.status === "rejected" || answer.value.status === "lost",
      );
      if (unheard) throw lost();
    },

    summarize: async (thread) => {
      if (gone) throw lost();
      const unhold = hold(thread);
      const answer = await link.summarize(thread);
      if (answer.status === "lost") throw lost();
      if (answer.status === "refused") {
        unhold();
        return { kind: "refused", code: "FAROL_COMPACTION_TURN_ACTIVE" };
      }
      summaries.set(thread, {
        summary: answer.value.summary,
        released: false,
        unhold,
      });
      return { kind: "taken" };
    },

    summarized: async (thread) => {
      const taken = summaries.get(thread);
      if (!taken) return;
      if (taken.released) throw lost();
      taken.released = true;
      done(await freeing(() => link.summarized(thread, taken.summary)));
      summaries.delete(thread);
      taken.unhold();
    },

    held: (thread) => holds.has(thread),

    turn: (thread) => {
      // The thread's newest turn that has or may have a page to come.
      let found: "none" | "admitting" | number = "none";
      for (const turn of turns.values()) {
        if (turn.thread !== thread || turn.dropped) continue;
        switch (turn.stage) {
          case "claiming":
          case "claimed":
          case "refusing":
            found = "admitting";
            break;
          case "started":
          case "settling":
            found = turn.epoch;
            break;
          case "admitted":
          case "over":
          case "returned":
        }
      }
      return found;
    },

    cancel: async (thread, epoch) => {
      if (unanswered.get(thread) === epoch) return "outcome_unknown";
      const answer = await link.cancel(thread, epoch);
      if (answer.status === "done") return answer.value.stop;
      if (answer.status === "refused") return "unavailable";
      unanswered.set(thread, epoch);
      return "outcome_unknown";
    },

    retire: () => {
      gone = true;
      for (const [ref, turn] of turns) {
        if (turn.ended) continue;
        turn.ended = true;
        listener(ref, turn.round, UNKNOWN);
      }
    },

    watch: (ended) => {
      listener = ended;
    },
  };
}
