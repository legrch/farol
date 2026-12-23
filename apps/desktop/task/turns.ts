import type { RouteTurnCallbacks } from "../bridge/route.ts";
import type { RouteTurnOwner, TurnRef } from "../provider/owner";
import type { WritersEnded } from "./remote";
import {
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
}>;

export type RouteTurns = Readonly<{
  // What the Route B runtime is given. It connects on the first call.
  owner: () => RouteTurnOwner;
  turn: (threadId: string) => ReturnType<RemoteTurnOwner["turn"]>;
  // Changes as a turn of the thread is claimed, started or ended and again when
  // Go has answered: what a page showed at another mark says nothing of what Go
  // wrote since.
  mark: (threadId: string) => number;
  cancel: (threadId: string, epoch: number) => Promise<RouteCancellation>;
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

export function createRouteTurns(ports: RouteTurnsPorts): RouteTurns {
  let remote: RemoteTurnOwner | null = null;
  let link: RouteTurnLink | null = null;
  let given: RouteTurnOwner | null = null;
  // The claimed turns whose end Go has not answered.
  const unended = new Set<TurnRef>();
  // The thread of each received turn, the threads a turn was claimed on and
  // whether the answer of a claimed turn's end was lost: kept for the whole
  // run, since Quit may come long after.
  const threads = new Map<TurnRef, string>();
  const claimed = new Set<string>();
  const marks = new Map<string, number>();
  let unconfirmed = false;
  let closing: Promise<WritersEnded> | null = null;
  let allEnded = (): void => {};

  const end = (turn: TurnRef): void => {
    if (unended.delete(turn) && unended.size === 0) allEnded();
  };
  // A lost answer ends the wait too: nothing of the turn is sent again. What Go
  // made of that end stays unknown.
  const ending = <T>(turn: TurnRef, answer: Promise<T>): Promise<T> =>
    answer
      .catch((error: unknown) => {
        unconfirmed = true;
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
    if (thread !== undefined) marks.set(thread, (marks.get(thread) ?? 0) + 1);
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
        ? { ...answer, sends: { ...sends, open: () => closing === null } }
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
      if (!given) {
        remote = remoteOwner({
          connect: (callbacks) =>
            (link = ports.connect(callbacks) ?? unconnected()),
          desktop: ports.desktop,
        });
        given = tracked(behindCloses(remote, ports.closeUnderWay));
      }
      return given;
    },
    turn: (threadId) => remote?.turn(threadId) ?? "none",
    mark: (threadId) => marks.get(threadId) ?? 0,
    cancel: async (threadId, epoch) =>
      remote ? remote.cancel(threadId, epoch) : "unavailable",
    close: () =>
      (closing ??= new Promise<void>((resolve) => {
        allEnded = resolve;
        if (unended.size === 0) resolve();
      }).then(async () => {
        // Go may still owe the task a write of a turn whose end it answered.
        // Where no turn was claimed there is none, and nothing is asked.
        if (claimed.size > 0) {
          const drained = await link!.drain().catch(() => null);
          if (drained?.status !== "done" || drained.value.owing) {
            unconfirmed = true;
          }
        }
        return { tasks: claimed, unconfirmed };
      })),
  };
}
