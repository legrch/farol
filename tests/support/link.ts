import type {
  RouteAnswer,
  RouteTurnCallbacks,
} from "../../apps/desktop/bridge/route";
import type { TaskRef } from "../../apps/desktop/task/owner";
import type { FakeRegistry } from "./tasks";
import type { RouteTurnOwner } from "../../apps/desktop/provider/owner";
import type { RouteTurnLink } from "../../apps/desktop/provider/remote";

const done = <T>(value: T) => ({ status: "done", value }) as const;

type Method = Exclude<keyof RouteTurnLink, "poll">;

// Go's turns as a bridge that takes every step, unless the test gives the
// answer of a method itself.
export function scriptedLink() {
  const sent: Method[] = [];
  // The answer of a method, when the test gives it itself.
  const scripted = new Map<Method, Promise<RouteAnswer<unknown>>>();
  let number = 0;
  let epoch = 0;
  const answers: Record<Method, () => unknown> = {
    receive: () => done({ turn: (number += 1), round: 1, continuation: false }),
    admit: () => done(null),
    abandon: () => done(null),
    begin: () => done({ epoch: (epoch += 1), admission: `admission-${epoch}` }),
    start: () => done({ epoch }),
    refuse: () => done({ kind: "failed", code: "CHATGPT_TASK_ERROR" }),
    call: () => done({ callId: "call" }),
    output: () => done({ callId: "call", round: 2, verdict: null }),
    finish: () => done(null),
    deliver: () => done(null),
    break: () => done(null),
    grant: () => done({ permit: "granted", grant: 1 }),
    report: () => done({ accepted: true }),
    settle: () => done({ acknowledge: true, host: { kind: "completed" } }),
    lost: () => done({ ended: true, code: "X", callId: null }),
    summarize: () => done({ summary: 1 }),
    summarized: () => done(null),
    cancel: () => done({ stop: "cancelled" }),
    drain: () => done({ owing: false }),
  };
  const link = Object.fromEntries(
    Object.entries(answers).map(([method, answer]) => [
      method,
      () => {
        sent.push(method as Method);
        const given = scripted.get(method as Method);
        scripted.delete(method as Method);
        return given ?? Promise.resolve(answer());
      },
    ]),
  ) as unknown as Omit<RouteTurnLink, "poll">;
  return {
    sent,
    // Holds the next answer of a method until the test gives it.
    hold: (method: Method) => {
      let give!: (answer: RouteAnswer<unknown>) => void;
      scripted.set(
        method,
        new Promise((resolve) => {
          give = resolve;
        }),
      );
      return (answer?: RouteAnswer<unknown>) =>
        give(answer ?? (answers[method]() as RouteAnswer<unknown>));
    },
    link: { ...link, poll: async () => undefined } as RouteTurnLink,
  };
}

let received = 0;
export async function admitted(owner: RouteTurnOwner, thread = "thread") {
  const receipt = await owner.receive({
    thread,
    identity: String((received += 1)).padStart(64, "0"),
    key: String(received).padStart(64, "0"),
    binding: "b".repeat(64),
    mentions: [],
  });
  if (receipt.kind !== "new") throw new Error("FIXTURE_NOT_RECEIVED");
  await owner.admit(receipt.turn, "1".repeat(64));
  return receipt.turn;
}

export async function started(owner: RouteTurnOwner, thread?: string) {
  const turn = await admitted(owner, thread);
  await owner.claim(turn);
  await owner.start(turn);
  return turn;
}

// Go's turns over the fake task registry, writing each turn's task as the Go
// service does and saying so; and the desktop's client of that registry, which
// like the real one learns of those writes only from an answer to itself.
export function goOverRegistry(go: FakeRegistry) {
  let cached = go.state;
  const answering =
    <A extends unknown[], R>(ask: (...args: A) => Promise<R>) =>
    async (...args: A): Promise<R> => {
      try {
        return await ask(...args);
      } finally {
        cached = go.state;
      }
    };
  const liveTasks = {
    get state() {
      return cached;
    },
    get usable() {
      return go.usable;
    },
    giveUp: () => go.giveUp(),
    ref: (taskId: string) => go.ref(taskId),
    conversationUrl: (taskId: string) => go.conversationUrl(taskId),
    open: answering(() => go.open()),
    read: answering(() => go.read()),
    admit: answering((...args: Parameters<FakeRegistry["admit"]>) =>
      go.admit(...args),
    ),
    cancel: answering((...args: Parameters<FakeRegistry["cancel"]>) =>
      go.cancel(...args),
    ),
    cancelled: answering((...args: Parameters<FakeRegistry["cancelled"]>) =>
      go.cancelled(...args),
    ),
    observe: answering((...args: Parameters<FakeRegistry["observe"]>) =>
      go.observe(...args),
    ),
    edit: answering((...args: Parameters<FakeRegistry["edit"]>) =>
      go.edit(...args),
    ),
    close: answering((...args: Parameters<FakeRegistry["close"]>) =>
      go.close(...args),
    ),
    drain: answering(() => go.drain()),
    // A judgement writes nothing, so what the desktop holds stays.
    steps: (...args: Parameters<FakeRegistry["steps"]>) => go.steps(...args),
  };

  const connect = (callbacks: RouteTurnCallbacks): RouteTurnLink => {
    let number = 0;
    let epoch = 0;
    const threads = new Map<number, string>();
    const turns = new Map<number, Readonly<{ ref: TaskRef; epoch: number }>>();
    const wrote = () => callbacks.tasksChanged();
    const end = async (
      turn: number,
      result: "completed" | "outcome_unknown",
    ) => {
      const held = turns.get(turn);
      // A settlement Go could not store is owed there, not here.
      if (held) await go.settle(held.ref, held.epoch, result);
      wrote();
    };
    return {
      ...scriptedLink().link,
      receive: async (request) => {
        threads.set((number += 1), request.thread);
        return done({ turn: number, round: 1, continuation: false });
      },
      begin: async (turn) => {
        const thread = threads.get(turn)!;
        const at = (epoch += 1);
        const held = go.ref(thread);
        const answer = held
          ? await go.begin(held, at)
          : await go.admit({ origin: "thread", threadId: thread, epoch: at });
        wrote();
        if (answer.status !== "done") {
          return answer.status === "unknown"
            ? { status: "lost", code: answer.code }
            : { status: "refused", code: answer.code };
        }
        const admission = answer.value.turnId;
        turns.set(turn, {
          ref: { taskId: thread, turnId: admission },
          epoch: at,
        });
        return done({ epoch: at, admission });
      },
      start: async (turn) => {
        const held = turns.get(turn)!;
        await go.launch(held.ref, held.epoch);
        wrote();
        return done({ epoch: held.epoch });
      },
      refuse: async (turn, code) => {
        await end(turn, "completed");
        return done({ kind: "failed" as const, code });
      },
      settle: async (turn, page) => {
        await end(
          turn,
          page.state === "unknown" ? "outcome_unknown" : "completed",
        );
        return done({
          acknowledge: false,
          host: { kind: "completed" as const },
        });
      },
      cancel: async (thread, at) => {
        const ticket = await go.cancel(go.ref(thread)!, at);
        if (ticket.status !== "done") return done({ stop: "not_running" });
        const stop = await callbacks.stop(thread, at);
        if (stop === "cancelled" || stop === "outcome_unknown") {
          await go.cancelled(ticket.value.ticket, at, stop);
        }
        wrote();
        return done({ stop });
      },
    };
  };
  return { liveTasks, connectRouteTurns: connect };
}
