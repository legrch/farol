// Stand-in turn owners for tests: one that answers late, as an owner in another
// process would, and one whose answer to one method never comes or is refused.
import path from "node:path";
import {
  PrivateProviderTurnJournal,
  type ProviderTurnJournal,
} from "../../apps/desktop/provider/journal";
import { localOwner } from "../../apps/desktop/provider/local";
import type { RouteTurnOwner } from "../../apps/desktop/provider/owner";
import { RouteBAdmission } from "../../apps/desktop/provider/threads";
import type {
  RouteBSurfaceAdmission,
  RouteBTaskSurfaces,
} from "../../apps/desktop/runtime/route";

const tick = () => new Promise<void>((resolve) => setImmediate(resolve));

// mulberry32: the same seed gives the same delays.
function generator(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let value = Math.imul(state ^ (state >>> 15), state | 1);
    value ^= value + Math.imul(value ^ (value >>> 7), value | 61);
    return ((value ^ (value >>> 14)) >>> 0) / 4_294_967_296;
  };
}

type Method = Exclude<keyof RouteTurnOwner, "held" | "watch">;
type Loose = (...args: readonly unknown[]) => Promise<unknown>;

const METHODS: readonly Method[] = [
  "receive",
  "admit",
  "abandon",
  "claim",
  "start",
  "refuse",
  "call",
  "output",
  "deliver",
  "broken",
  "settle",
  "finish",
  "end",
  "close",
  "summarize",
  "summarized",
];

export function wrapped(
  inner: RouteTurnOwner,
  around: (method: Method, ask: Loose, args: readonly unknown[]) => unknown,
): RouteTurnOwner {
  const answers = Object.fromEntries(
    METHODS.map((method) => [
      method,
      (...args: unknown[]) =>
        around(method, inner[method] as unknown as Loose, args),
    ]),
  ) as unknown as Omit<RouteTurnOwner, "held" | "watch">;
  return {
    ...answers,
    held: (thread) => inner.held(thread),
    watch: (ended) => inner.watch(ended),
  };
}

// Where the Go rules allow a transition of a turn, by what the turn has taken
// before it in the order the owner applied them.
const AFTER: Partial<Record<Method, readonly Method[]>> = {
  admit: ["receive"],
  abandon: ["receive"],
  claim: ["admit"],
  start: ["claim"],
  refuse: ["claim"],
  call: ["start"],
  output: ["call"],
  deliver: ["start"],
  settle: ["start"],
};

// Answers every question only after a number of turns of the event loop, both
// before and after the owner decides, so that two questions can overtake each
// other. `violations` lists transitions the Go rules would not have taken.
export function delayedOwner(seed: number) {
  const random = generator(seed);
  const later = async () => {
    for (let left = Math.floor(random() * 6); left > 0; left -= 1) await tick();
  };
  let pending = 0;
  const taken = new Map<number, Set<Method>>();
  const violations: string[] = [];
  const note = (method: Method, turn: number) => {
    const steps = taken.get(turn) ?? new Set();
    taken.set(turn, steps);
    // A turn refused before its claim is settled as it is: the owner in
    // another process ends it as a lost host.
    const needs: readonly Method[] | undefined =
      method === "settle" && !steps.has("claim") ? ["admit"] : AFTER[method];
    if (needs && !needs.every((step) => steps.has(step))) {
      violations.push(`${method} of turn ${turn} before ${needs.join()}`);
    }
    steps.add(method);
  };
  return {
    violations,
    pending: () => pending,
    wrap: (inner: RouteTurnOwner): RouteTurnOwner =>
      wrapped(inner, async (method, question, args) => {
        pending += 1;
        try {
          await later();
          const [turn] = args;
          if (typeof turn === "number") note(method, turn);
          const answer = await question(...args);
          const receipt = answer as { kind?: string; turn?: number };
          if (method === "receive" && receipt.kind === "new") {
            note(method, receipt.turn!);
          }
          await later();
          return answer;
        } finally {
          pending -= 1;
        }
      }),
  };
}

// An owner whose answer to `method` never comes, or comes as a rejection; with
// `applied`, the owner has decided by then and only the answer is lost.
export function losingOwner(
  method: Method,
  how: "never" | "rejects",
  applied = false,
) {
  const asked: Method[] = [];
  return {
    asked,
    wrap: (inner: RouteTurnOwner): RouteTurnOwner =>
      wrapped(inner, async (name, question, args) => {
        asked.push(name);
        if (name !== method) return question(...args);
        if (applied) await question(...args);
        if (how === "rejects") throw new Error("OWNER_ANSWER_LOST");
        return new Promise(() => undefined);
      }),
  };
}

// The owner of a test that runs no Go core: today's rules over the private
// journal under `stateRoot`.
export function testOwner(
  stateRoot: string,
  journal: ProviderTurnJournal = new PrivateProviderTurnJournal({
    root: path.join(stateRoot, "provider-turns"),
  }),
): RouteTurnOwner {
  return localOwner({ journal, threads: new RouteBAdmission() });
}

// The surfaces of a test with no task to admit: the page is whatever
// `surfaceFor` gives once the turn is claimed.
export function claimedSurfaces(
  surfaceFor: (threadId: string) => Promise<RouteBSurfaceAdmission>,
): RouteBTaskSurfaces {
  return {
    admit: async (threadId) => ({
      ok: true,
      open: () => surfaceFor(threadId),
      release: () => undefined,
    }),
  };
}

// What Go writes in its own process, stood over an owner of this one: a claim
// marks the thread's task, and a refusal or a settle ends the turn there.
export function writingOwner(
  inner: RouteTurnOwner,
  writes: Readonly<{
    claimed(threadId: string): void;
    ended(threadId: string, result: "completed" | "outcome_unknown"): void;
  }>,
): RouteTurnOwner {
  const threads = new Map<number, string>();
  const claimed = new Set<number>();
  const end = (turn: number, result: "completed" | "outcome_unknown") => {
    if (claimed.delete(turn)) writes.ended(threads.get(turn)!, result);
  };
  return {
    ...inner,
    receive: async (request) => {
      const receipt = await inner.receive(request);
      if (receipt.kind === "new") threads.set(receipt.turn, request.thread);
      return receipt;
    },
    claim: async (turn) => {
      const answer = await inner.claim(turn);
      if (answer.kind === "claimed") {
        claimed.add(turn);
        writes.claimed(threads.get(turn)!);
      }
      return answer;
    },
    refuse: async (turn, code) => {
      const answer = await inner.refuse(turn, code);
      end(turn, "completed");
      return answer;
    },
    settle: async (turn, page) => {
      const answer = await inner.settle(turn, page);
      end(turn, page.state === "unknown" ? "outcome_unknown" : "completed");
      return answer;
    },
  };
}
