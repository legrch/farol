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
}>;

export type RouteTurns = Readonly<{
  // What the Route B runtime is given. It connects on the first call.
  owner: () => RouteTurnOwner;
  turn: (threadId: string) => ReturnType<RemoteTurnOwner["turn"]>;
  cancel: (threadId: string, epoch: number) => Promise<RouteCancellation>;
  // Quit. No turn is claimed or started from this call on; resolves once Go has
  // answered the end of every turn claimed before it, and says whether each of
  // those answers came.
  close: () => Promise<WritersEnded>;
}>;

const CLOSED = "TASK_ROUTE_UNAVAILABLE";

// Without a Go core every call is a lost answer: nothing is sent and nothing is
// proven. No request gets this far, since Farol's tasks are not open then.
function unconnected(): RouteTurnLink {
  const lose = async () =>
    ({ status: "lost", code: "route_turn_channel_lost" }) as const;
  return {
    poll: async () => undefined,
    receive: lose,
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
  let given: RouteTurnOwner | null = null;
  // The claimed turns whose end Go has not answered.
  const unended = new Set<TurnRef>();
  // The thread of each received turn, the threads a turn was claimed on and
  // whether the answer of a claimed turn's end was lost: kept for the whole
  // run, since Quit may come long after.
  const threads = new Map<TurnRef, string>();
  const claimed = new Set<string>();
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
      .finally(() => end(turn));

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
      const answer = await owner.claim(turn);
      if (answer.kind === "refused") end(turn);
      return answer;
    },
    // A turn that Quit found before its page began is never submitted: the
    // run's end then refuses the claimed turn, or settles the started one.
    start: async (turn) => {
      if (closing) return { kind: "refused", code: CLOSED };
      const answer = await owner.start(turn);
      if (answer.kind !== "started") return answer;
      if (closing) return { kind: "refused", code: CLOSED };
      const { sends } = answer;
      // Read by the page in the step that presses Send: a permit it holds then
      // is left unused and reported as withheld.
      return sends
        ? { ...answer, sends: { ...sends, open: () => closing === null } }
        : answer;
    },
    refuse: (turn, code) => ending(turn, owner.refuse(turn, code)),
    settle: (turn, page) => ending(turn, owner.settle(turn, page)),
  });

  return {
    owner: () => {
      if (!given) {
        remote = remoteOwner({
          connect: (callbacks) => ports.connect(callbacks) ?? unconnected(),
          desktop: ports.desktop,
        });
        given = tracked(remote);
      }
      return given;
    },
    turn: (threadId) => remote?.turn(threadId) ?? "none",
    cancel: async (threadId, epoch) =>
      remote ? remote.cancel(threadId, epoch) : "unavailable",
    close: () =>
      (closing ??= new Promise<WritersEnded>((resolve) => {
        allEnded = () => resolve({ tasks: claimed, unconfirmed });
        if (unended.size === 0) allEnded();
      })),
  };
}
