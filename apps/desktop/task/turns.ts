import type { RouteTurnCallbacks } from "../bridge/route.ts";
import type { RoundRef, RouteTurnOwner, TurnRef } from "../provider/owner";
import type { WritersEnded } from "./remote";
import {
  lost,
  remoteOwner,
  type RemoteTurnOwner,
  type RouteCancellation,
  type RouteTurnDesktop,
  type RouteTurnLink,
} from "../provider/remote";

// The Route B turns of Codex host threads are Go's: it decides them and writes
// their tasks. This is the desktop's side: the connection to that owner, which
// turn a thread is on for its task's Cancel, and which claimed turns have not
// ended, for Quit.

export type RouteTurnsPorts = Readonly<{
  // The one bridge to Go's turns; null while there is no Go core.
  connect: (callbacks: RouteTurnCallbacks) => RouteTurnLink | null;
  desktop: RouteTurnDesktop;
  // The close of a thread's task that is under way, asked as a request arrives.
  closeUnderWay: CloseUnderWay;
  // Whether a summary page that a Go core before the current one asked for
  // still runs for the thread.
  leftSummary: (thread: string) => boolean;
}>;

export type RouteTurns = Readonly<{
  // What the Route B runtime is given. It connects on the first call.
  owner: () => RouteTurnOwner;
  // `left`: a page of a core that is gone still runs for the thread. No core
  // cancels it.
  turn: (threadId: string) => ReturnType<RemoteTurnOwner["turn"]> | "left";
  // Changes as a turn of the thread is claimed, started or ended and again when
  // Go has answered: what a page showed at another mark says nothing of what Go
  // wrote since. Another core changes it for the threads of the turns before,
  // and it does not stand still while a page is left: what that page shows
  // would undo the unknown outcome the new core gave the task.
  mark: (threadId: string) => number;
  cancel: (threadId: string, epoch: number) => Promise<RouteCancellation>;
  // Another Go core took over: the owner already given goes on over that one.
  // Called once the core before it has ended and the tasks were read again.
  // Every turn of the core before stays lost, and its thread is held until its
  // page ends.
  replace: () => void;
  // Quit. No turn is claimed or started from this call on; resolves once Go has
  // answered the end of every turn claimed before it, and says whether each of
  // those answers came.
  close: () => Promise<WritersEnded>;
}>;

const CLOSED = "TASK_ROUTE_UNAVAILABLE";

const CLOSING = "TASK_CLOSING";

// The close of a thread's task that is under way, if any: whether it goes on.
export type CloseUnderWay = (thread: string) => Promise<boolean> | null;

// The owner holds a thread as it receives a request or a summary of it, so a
// close that begins later finds the thread in use. Only one that had begun can
// overlap: it is asked here, before anything is read, held or recorded. One
// that goes on refuses the request, also where it has ended meanwhile; after
// one that Go refused, the request goes on. Nothing is awaited between
// that answer and the owner's call.
export function behindCloses(
  owner: RouteTurnOwner,
  closeUnderWay: CloseUnderWay,
): RouteTurnOwner {
  return {
    ...owner,
    receive: async (request) => {
      const close = closeUnderWay(request.thread);
      if (close !== null && (await close)) {
        return { kind: "refused", code: CLOSING };
      }
      return owner.receive(request);
    },
    summarize: async (thread) => {
      const close = closeUnderWay(thread);
      if (close !== null && (await close)) {
        return { kind: "refused", code: CLOSING };
      }
      return owner.summarize(thread);
    },
  };
}

// Without a Go core there are no tasks: a request is refused as such and holds
// no thread. Every other call is a lost answer: nothing is sent, nothing is
// proven.
function unconnected(): RouteTurnLink {
  const lose = async () =>
    ({ status: "lost", code: "route_turn_channel_lost" }) as const;
  return {
    poll: async () => undefined,
    receive: async () =>
      ({ status: "refused", code: "TASK_STATE_UNAVAILABLE" }) as const,
    admit: lose,
    abandon: lose,
    begin: lose,
    start: lose,
    refuse: lose,
    call: lose,
    output: lose,
    finish: lose,
    deliver: lose,
    break: lose,
    grant: lose,
    report: lose,
    settle: lose,
    lost: lose,
    summarize: lose,
    summarized: lose,
    cancel: lose,
    drain: lose,
  };
}

// The turns of one Go core. Every core counts its turns and epochs from 1, so
// what this process hands out is that number above `base`, the highest handed
// out before the core was connected: a number up to the current base is of a
// core that is gone, and no two cores share one.
type Core = Readonly<{
  base: number;
  link: RouteTurnLink;
  owner: RemoteTurnOwner;
}>;

export function createRouteTurns(ports: RouteTurnsPorts): RouteTurns {
  let core: Core | null = null;
  let highest = 0;
  let given: RouteTurnOwner | null = null;
  let listener: (turn: TurnRef, round: RoundRef, code: string) => void = () =>
    undefined;
  // The threads being summarized, each with the core that took it.
  const summaries = new Map<string, Core>();
  // The claimed turns whose end Go has not answered, or whose page has not
  // ended where their core is gone.
  const unended = new Set<TurnRef>();
  // The thread of each received turn; and of the current core the threads a
  // turn was claimed on and whether the answer of a claimed turn's end was
  // lost: kept as long as it runs, since Quit may come long after.
  const threads = new Map<TurnRef, string>();
  const claimed = new Set<string>();
  const marks = new Map<string, number>();
  let unconfirmed = false;
  let closing: Promise<WritersEnded> | null = null;
  let allEnded = (): void => {};

  const gone = (turn: TurnRef): boolean => turn <= (core?.base ?? 0);
  // Quit waits for no turn of a core that can answer nothing.
  const awaited = (): boolean => [...unended].some((turn) => !gone(turn));

  const end = (turn: TurnRef): void => {
    if (unended.delete(turn) && !awaited()) allEnded();
  };
  // A lost answer ends the wait too: nothing of the turn is sent again. What Go
  // made of that end stays unknown.
  const ending = <T>(turn: TurnRef, answer: Promise<T>): Promise<T> =>
    answer
      .catch((error: unknown) => {
        // What a core that is gone left was settled as the next one opened the
        // tasks.
        if (!gone(turn)) unconfirmed = true;
        throw error;
      })
      .finally(() => {
        bump(turn);
        end(turn);
      });

  // Called as a call that writes the turn's task leaves and as it ends. It adds
  // no step of its own to the call, whose order with its publications stands.
  const bump = (turn: TurnRef): void => {
    const thread = threads.get(turn);
    if (thread !== undefined) advance(thread);
  };
  const advance = (thread: string): void => {
    marks.set(thread, (marks.get(thread) ?? 0) + 1);
  };

  const connected = (): Core => {
    const base = highest;
    let link!: RouteTurnLink;
    const owner: RemoteTurnOwner = remoteOwner({
      connect: (callbacks) =>
        (link = ports.connect(callbacks) ?? unconnected()),
      desktop: {
        ...ports.desktop,
        stop: async (thread, epoch, bound) =>
          owner === core?.owner
            ? ports.desktop.stop(thread, base + epoch, bound)
            : "outcome_unknown",
      },
    });
    owner.watch((turn, round, code) => {
      if (owner === core?.owner) listener(base + turn, round, code);
    });
    return { base, link, owner };
  };

  // The number this process hands out for one of a core's own. One that is gone
  // hands out none: its late answer is lost.
  const numbered = (from: Core, own: number): number => {
    if (from !== core) throw lost();
    highest = Math.max(highest, from.base + own);
    return from.base + own;
  };
  // The current core's own number of a turn. What was asked about a turn of
  // another core is never asked of this one.
  const own = (turn: TurnRef): number => {
    if (gone(turn)) throw lost();
    return turn - core!.base;
  };
  const withEpoch = <T extends Readonly<{ kind: string; epoch?: number }>>(
    from: Core,
    answer: T,
  ): T =>
    answer.epoch === undefined
      ? answer
      : { ...answer, epoch: numbered(from, answer.epoch) };

  // A page or a summary of a core that is gone still works on the thread. The
  // compaction gives a summary up as its core ends; its page runs on.
  const left = (thread: string): boolean =>
    (summaries.get(thread) ?? core) !== core ||
    ports.leftSummary(thread) ||
    [...unended].some((turn) => gone(turn) && threads.get(turn) === thread);

  // The current core's owner, under the numbers this process hands out.
  const overCores: RouteTurnOwner = {
    receive: async (request) => {
      // Nothing is taken: the host may ask again once the page has ended.
      if (left(request.thread)) {
        return { kind: "refused", code: "FAROL_PROVIDER_BUSY" };
      }
      const from = core!;
      const receipt = await from.owner.receive(request);
      return receipt.kind === "refused"
        ? receipt
        : { ...receipt, turn: numbered(from, receipt.turn) };
    },
    admit: async (turn, intent) => core!.owner.admit(own(turn), intent),
    abandon: async (turn) => core!.owner.abandon(own(turn)),
    claim: async (turn) => {
      const from = core!;
      const answer = await from.owner.claim(own(turn));
      return answer.kind === "claimed" ? withEpoch(from, answer) : answer;
    },
    start: async (turn) => {
      const from = core!;
      const answer = await from.owner.start(own(turn));
      return answer.kind === "started" ? withEpoch(from, answer) : answer;
    },
    refuse: async (turn, code) => core!.owner.refuse(own(turn), code),
    call: async (turn, issue) => core!.owner.call(own(turn), issue),
    output: async (turn, replay) => core!.owner.output(own(turn), replay),
    deliver: async (turn, answer) => core!.owner.deliver(own(turn), answer),
    broken: async (turn) => core!.owner.broken(own(turn)),
    settle: async (turn, page) => core!.owner.settle(own(turn), page),
    finish: async (turn, round) => core!.owner.finish(own(turn), round),
    end: async (turn, cause, round) => core!.owner.end(own(turn), cause, round),
    close: () => core!.owner.close(),
    summarize: async (thread) => {
      if (left(thread)) {
        return { kind: "refused", code: "FAROL_COMPACTION_TURN_ACTIVE" };
      }
      const from = core!;
      const answer = await from.owner.summarize(thread);
      if (from !== core) throw lost();
      if (answer.kind === "taken") summaries.set(thread, from);
      return answer;
    },
    summarized: async (thread) => {
      const from = summaries.get(thread) ?? core!;
      summaries.delete(thread);
      if (from !== core) throw lost();
      await from.owner.summarized(thread);
    },
    held: (thread) => left(thread) || core!.owner.held(thread),
    watch: (ended) => {
      listener = ended;
    },
  };

  const tracked = (owner: RouteTurnOwner): RouteTurnOwner => ({
    ...owner,
    receive: async (request) => {
      const receipt = await owner.receive(request);
      if (receipt.kind === "new") threads.set(receipt.turn, request.thread);
      return receipt;
    },
    claim: async (turn) => {
      if (closing) {
        // The claim is never sent, and the record of a turn that reached no
        // page is released as for any other: the host may ask again.
        await owner
          .settle(turn, {
            state: "not_submitted",
            code: CLOSED,
            matches: false,
          })
          .catch(() => undefined);
        return { kind: "refused", code: CLOSED };
      }
      unended.add(turn);
      const thread = threads.get(turn);
      if (thread !== undefined) claimed.add(thread);
      // A claim whose answer is lost stays until the run's end is reported.
      bump(turn);
      let answer;
      try {
        answer = await owner.claim(turn);
      } finally {
        bump(turn);
      }
      if (answer.kind === "refused") end(turn);
      return answer;
    },
    // A turn that Quit found before its page began is never submitted: the
    // run's end then refuses the claimed turn, or settles the started one.
    start: async (turn) => {
      if (closing) return { kind: "refused", code: CLOSED };
      bump(turn);
      let answer;
      try {
        answer = await owner.start(turn);
      } finally {
        bump(turn);
      }
      if (answer.kind !== "started") return answer;
      if (closing) return { kind: "refused", code: CLOSED };
      const { sends } = answer;
      // Read by the page in the step that presses Send: a permit it holds then
      // is left unused and reported as withheld.
      return sends
        ? {
            ...answer,
            sends: { ...sends, open: () => closing === null && !gone(turn) },
          }
        : answer;
    },
    refuse: (turn, code) => {
      bump(turn);
      return ending(turn, owner.refuse(turn, code));
    },
    settle: (turn, page) => {
      bump(turn);
      return ending(turn, owner.settle(turn, page));
    },
  });

  return {
    owner: () => {
      core ??= connected();
      return (given ??= tracked(behindCloses(overCores, ports.closeUnderWay)));
    },
    turn: (threadId) => {
      if (left(threadId)) return "left";
      const turn = core?.owner.turn(threadId) ?? "none";
      return typeof turn === "number" ? core!.base + turn : turn;
    },
    mark: (threadId) => {
      if (left(threadId)) advance(threadId);
      return marks.get(threadId) ?? 0;
    },
    cancel: async (threadId, epoch) =>
      core && epoch > core.base
        ? core.owner.cancel(threadId, epoch - core.base)
        : "unavailable",
    replace: () => {
      // Nothing was connected: the first use connects the core of then.
      if (!core) return;
      const next = connected();
      // Told while the numbers of its turns are still the current ones.
      core.owner.retire();
      core = next;
      claimed.forEach(advance);
      claimed.clear();
      unconfirmed = false;
      if (!awaited()) allEnded();
    },
    close: () =>
      (closing ??= new Promise<void>((resolve) => {
        allEnded = resolve;
        if (!awaited()) resolve();
      }).then(async () => {
        // Go may still owe the task a write of a turn whose end it answered.
        // Where no turn was claimed there is none, and nothing is asked.
        if (claimed.size > 0) {
          const drained = await core!.link.drain().catch(() => null);
          if (drained?.status !== "done" || drained.value.owing) {
            unconfirmed = true;
          }
        }
        return { tasks: claimed, unconfirmed };
      })),
  };
}
