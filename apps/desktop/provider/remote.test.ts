// The turn owner in another process, over a scripted bridge that decides by the
// rules of the local owner. One contract holds for both owners; the rest is
// what only the remote one can meet. The bridge is scripted: nothing here is
// evidence about the Go service, which tests/contract/remote-turn.test.ts runs.
import { afterEach, describe, expect, it, vi } from "vitest";

import type { RouteAnswer, RouteTurnCallbacks } from "../bridge/route";
import {
  startCodexChatGptProvider,
  type CodexChatGptConversation,
  type CodexChatGptProviderRuntime,
} from "./chatgpt";
import type { ProviderTurnJournal } from "../../../tests/support/journal";
import { localOwner } from "../../../tests/support/turns";
import type { PageEnd, Replay, RouteTurnOwner, TurnRequest } from "./owner";
import {
  remoteOwner,
  type RouteTurnDesktop,
  type RouteTurnLink,
} from "./remote";

const sha = (digit: string) => digit.repeat(64);

function memoryJournal() {
  const records = new Map<string, string>();
  return {
    records,
    admit: async (key: string, intent: string) => {
      const existing = records.get(key);
      if (existing === undefined) {
        records.set(key, intent);
        return "admitted" as const;
      }
      return existing === intent
        ? ("replayed" as const)
        : ("conflict" as const);
    },
    release: async (key: string) => {
      records.delete(key);
    },
  } satisfies ProviderTurnJournal & { records: Map<string, string> };
}

type Method = Exclude<keyof RouteTurnLink, "poll">;
type Override = RouteAnswer<unknown> | Promise<RouteAnswer<unknown>>;

const done = <T>(value: T) => ({ status: "done", value }) as const;
const refused = (code: string, reason?: string) =>
  ({
    status: "refused",
    code,
    ...(reason === undefined ? {} : { reason }),
  }) as const;
const lost = (code: string) => ({ status: "lost", code }) as const;

function scriptedBridge() {
  const journal = memoryJournal();
  const rules = localOwner({ journal });
  // Every request sent, in order, with what it named.
  const sent: unknown[][] = [];
  // The answers that stand in for the next requests of a method, undecided.
  const scripted = new Map<Method, Override>();
  // Answers for several requests of a method in a row, and for all of them.
  const queued = new Map<Method, Override[]>();
  const always = new Map<Method, Override>();
  const rounds = new Map<number, number>();
  const stages = new Map<number, "admitted" | "claimed" | "started">();
  let callbacks!: RouteTurnCallbacks;
  let epoch = 0;
  let number = 0;
  let channel = true;

  const decide: Omit<RouteTurnLink, "poll"> = {
    receive: async (request) => {
      const receipt = await rules.receive({
        ...request,
        identity: request.key,
      });
      if (receipt.kind === "refused") return refused(receipt.code);
      if (receipt.kind === "continuation") {
        return done({ turn: receipt.turn, round: 0, continuation: true });
      }
      rounds.set(receipt.turn, 1);
      stages.set(receipt.turn, "admitted");
      return done({ turn: receipt.turn, round: 1, continuation: false });
    },
    admit: async (turn, intent) => {
      const answer = await rules.admit(turn, intent);
      return answer.kind === "admitted" ? done(null) : refused(answer.code);
    },
    abandon: async (turn) => {
      await rules.abandon(turn);
      return done(null);
    },
    begin: async (turn) => {
      const answer = await rules.claim(turn);
      if (answer.kind === "refused") return refused(answer.code);
      stages.set(turn, "claimed");
      return done({ epoch: (epoch += 1), admission: `task-${turn}` });
    },
    start: async (turn) => {
      const answer = await rules.start(turn);
      if (answer.kind === "refused") return refused(answer.code);
      stages.set(turn, "started");
      return done({ epoch });
    },
    refuse: async (turn, code) =>
      stages.get(turn) === "claimed"
        ? done(await rules.refuse(turn, code))
        : refused("FAROL_TURN_STATE_INVALID"),
    call: async (turn, entropy, digest) => {
      const answer = await rules.call(turn, { entropy, digest });
      return answer.kind === "issued"
        ? done({ callId: answer.callId })
        : refused(answer.code);
    },
    output: async (turn, replay) => {
      const answer = await rules.output(turn, replay);
      if (answer.kind === "refused") {
        return refused("FAROL_CONTINUATION_INVALID", answer.reason);
      }
      const round = rounds.get(turn)! + 1;
      rounds.set(turn, round);
      return done({
        callId: answer.callId,
        round,
        verdict: answer.verdict,
      });
    },
    finish: async () => done(null),
    deliver: async (turn, answered) =>
      (await rules.deliver(turn, answered)) === "delivered"
        ? done(null)
        : refused("FAROL_PROVIDER_STREAM_INVALID"),
    break: async (turn) => {
      await rules.broken(turn);
      return done(null);
    },
    grant: async () => done({ permit: "granted", grant: (number += 1) }),
    report: async () => done({ accepted: true }),
    settle: async (turn, page) =>
      stages.get(turn) === "started"
        ? done(await rules.settle(turn, page))
        : refused("FAROL_TURN_STATE_INVALID"),
    lost: async (turn, round) => {
      if (rounds.get(turn) !== round) {
        return done({ ended: false, code: null, callId: null });
      }
      await rules.end(
        turn,
        stages.get(turn) === "admitted" ? "unstarted" : "lost",
      );
      return done({
        ended: true,
        code: "FAROL_HOST_DELIVERY_LOST",
        callId: null,
      });
    },
    summarize: async (thread) => {
      const answer = await rules.summarize(thread);
      return answer.kind === "taken"
        ? done({ summary: (number += 1) })
        : refused(answer.code);
    },
    summarized: async (thread) => {
      await rules.summarized(thread);
      return done(null);
    },
    cancel: async () => done({ stop: "cancelled" as const }),
    drain: async () => done({ owing: false }),
  };

  const link = Object.fromEntries(
    Object.entries(decide).map(([method, answer]) => [
      method,
      (...args: unknown[]) => {
        if (!channel) return Promise.resolve(lost("route_turn_channel_lost"));
        sent.push([method, ...args]);
        const override =
          queued.get(method as Method)?.shift() ??
          always.get(method as Method) ??
          scripted.get(method as Method);
        if (override) {
          scripted.delete(method as Method);
          return Promise.resolve(override);
        }
        return (answer as (...args: unknown[]) => unknown)(...args);
      },
    ]),
  ) as unknown as Omit<RouteTurnLink, "poll">;

  const poll = vi.fn(async () => undefined);
  return {
    journal,
    sent,
    scripted,
    queued,
    always,
    poll,
    methods: () => sent.map(([method]) => method),
    callbacks: () => callbacks,
    // The channel is gone: nothing is sent and every answer is lost.
    cut: () => {
      channel = false;
      callbacks.lost();
    },
    connect: (heard: RouteTurnCallbacks): RouteTurnLink => {
      callbacks = heard;
      return { ...link, poll };
    },
  };
}

const quiet: RouteTurnDesktop = {
  stop: async () => "cancelled",
  tasksChanged: () => undefined,
};

function remote(desktop: Partial<RouteTurnDesktop> = {}, stopMs?: number) {
  const bridge = scriptedBridge();
  const owner = remoteOwner({
    connect: bridge.connect,
    desktop: { ...quiet, ...desktop },
    ...(stopMs === undefined ? {} : { stopMs }),
  });
  return { bridge, owner };
}

function local() {
  const journal = memoryJournal();
  return { owner: localOwner({ journal }), records: journal.records };
}

function request(turn: string, thread = "thread"): TurnRequest {
  return {
    thread,
    identity: turn.padStart(64, "0"),
    key: turn.padStart(64, "0"),
    binding: sha("b"),
    mentions: [],
  };
}

const completed: PageEnd = { state: "completed", code: null, matches: true };
const unsent: PageEnd = {
  state: "not_submitted",
  code: "CHATGPT_SUBMIT_UNAVAILABLE",
  matches: true,
};
const unknown: PageEnd = {
  state: "unknown",
  code: "CHATGPT_TASK_ERROR",
  matches: true,
};

function replay(callId: string, turn = "a"): Replay {
  return {
    key: turn.padStart(64, "0"),
    binding: sha("b"),
    unreadable: false,
    calls: [{ id: callId, digest: sha("c") }],
    outputs: [{ id: callId, digest: sha("d") }],
  };
}

async function received(owner: RouteTurnOwner, turn = "a", thread?: string) {
  const receipt = await owner.receive(request(turn, thread));
  if (receipt.kind !== "new") throw new Error("FIXTURE_NOT_RECEIVED");
  return receipt;
}

async function admitted(owner: RouteTurnOwner, turn = "a", thread?: string) {
  const receipt = await received(owner, turn, thread);
  await owner.admit(receipt.turn, sha("1"));
  return receipt;
}

async function started(owner: RouteTurnOwner, turn = "a", thread?: string) {
  const receipt = await admitted(owner, turn, thread);
  await owner.claim(receipt.turn);
  await owner.start(receipt.turn);
  return receipt;
}

const issue = async (owner: RouteTurnOwner, turn: number) => {
  const answer = await owner.call(turn, {
    entropy: "1".repeat(16),
    digest: sha("c"),
  });
  if (answer.kind !== "issued") throw new Error("FIXTURE_NOT_ISSUED");
  return answer.callId;
};

describe.each([
  ["local", local],
  [
    "remote",
    () => {
      const { owner, bridge } = remote();
      return { owner, records: bridge.journal.records };
    },
  ],
] as const)("the %s turn owner", (_name, compose) => {
  it("takes a turn through a call to its completed end", async () => {
    const { owner, records } = compose();
    const { turn, round } = await started(owner);
    expect(owner.held("thread")).toBe(true);
    await expect(owner.deliver(turn, true)).resolves.toBe("delivered");
    const callId = await issue(owner, turn);
    await owner.finish(turn, round);
    await expect(owner.receive(request("a"))).resolves.toEqual({
      kind: "refused",
      code: "FAROL_CONTINUATION_REQUIRED",
    });
    await expect(
      owner.output(turn, { ...replay(callId), binding: sha("e") }),
    ).resolves.toEqual({
      kind: "refused",
      reason: "FAROL_CONTINUATION_BINDING_INVALID",
    });
    await expect(owner.output(turn, replay(callId))).resolves.toMatchObject({
      kind: "accepted",
      callId,
      verdict: null,
    });
    await expect(owner.settle(turn, completed)).resolves.toEqual({
      acknowledge: true,
      host: { kind: "completed" },
    });
    expect(owner.held("thread")).toBe(false);
    expect(records.size).toBe(1);
  });

  it("refuses a repeat by the record", async () => {
    const { owner } = compose();
    const { turn } = await started(owner);
    await owner.settle(turn, unknown);
    for (const [intent, code] of [
      [sha("1"), "FAROL_TURN_ALREADY_SUBMITTED"],
      [sha("2"), "FAROL_TURN_INTENT_CONFLICT"],
    ] as const) {
      const again = await received(owner);
      await expect(owner.admit(again.turn, intent)).resolves.toEqual({
        kind: "refused",
        code,
      });
      expect(owner.held("thread")).toBe(false);
    }
  });

  it("frees the thread of a request given up before its record", async () => {
    const { owner } = compose();
    const { turn } = await received(owner);
    await owner.abandon(turn);
    expect(owner.held("thread")).toBe(false);
  });

  it("refuses the claim of a thread that runs a turn", async () => {
    const { owner } = compose();
    await started(owner, "a");
    const second = await admitted(owner, "b");
    await expect(owner.claim(second.turn)).resolves.toEqual({
      kind: "refused",
      code: "ROUTE_B_THREAD_BUSY",
    });
    expect(owner.held("thread")).toBe(true);
  });

  it("releases the record of a turn the task did not admit", async () => {
    const { owner, records } = compose();
    const { turn } = await admitted(owner);
    await owner.claim(turn);
    await expect(owner.refuse(turn, "TASK_CAPACITY_REACHED")).resolves.toEqual({
      kind: "failed",
      code: "TASK_CAPACITY_REACHED",
    });
    expect([owner.held("thread"), records.size]).toEqual([false, 0]);
  });

  it.each([
    ["releases", unsent, 0],
    ["keeps", unknown, 1],
  ] as const)(
    "%s the record by how the page ended",
    async (_word, page, size) => {
      const { owner, records } = compose();
      const { turn } = await started(owner);
      await expect(owner.settle(turn, page)).resolves.toEqual({
        acknowledge: false,
        host: { kind: "failed", code: page.code },
      });
      expect([owner.held("thread"), records.size]).toEqual([false, size]);
    },
  );

  it("releases the record of a host gone before the run", async () => {
    const { owner, records } = compose();
    const { turn, round } = await admitted(owner);
    await owner.end(turn, "unstarted", round);
    expect([owner.held("thread"), records.size]).toEqual([false, 0]);
  });

  it("holds the thread of a lost host until its page returns", async () => {
    const { owner } = compose();
    const { turn, round } = await started(owner);
    await owner.end(turn, "lost", round);
    expect(owner.held("thread")).toBe(true);
    await expect(owner.settle(turn, completed)).resolves.toEqual({
      acknowledge: false,
      host: { kind: "ended" },
    });
    expect(owner.held("thread")).toBe(false);
  });

  it("frees a claimed turn whose page never started", async () => {
    const { owner } = compose();
    const { turn } = await admitted(owner);
    await owner.claim(turn);
    await expect(owner.settle(turn, unsent)).resolves.toEqual({
      acknowledge: false,
      host: { kind: "failed", code: unsent.code },
    });
    expect(owner.held("thread")).toBe(false);
  });

  it("answers the host of a run that never claimed its turn", async () => {
    const { owner, records } = compose();
    const { turn } = await admitted(owner);
    await expect(owner.settle(turn, unsent)).resolves.toEqual({
      acknowledge: false,
      host: { kind: "failed", code: unsent.code },
    });
    expect([owner.held("thread"), records.size]).toEqual([false, 0]);
  });

  it("holds a summarized thread against turns and other summaries", async () => {
    const { owner } = compose();
    await expect(owner.summarize("thread")).resolves.toEqual({
      kind: "taken",
    });
    expect(owner.held("thread")).toBe(true);
    await expect(owner.summarize("thread")).resolves.toEqual({
      kind: "refused",
      code: "FAROL_COMPACTION_TURN_ACTIVE",
    });
    // The refused one's share is gone, the first one's stays.
    expect(owner.held("thread")).toBe(true);
    await owner.summarized("thread");
    expect(owner.held("thread")).toBe(false);
  });

  it("ends every host side at its close", async () => {
    const { owner } = compose();
    const { turn } = await started(owner);
    await owner.close();
    expect(owner.held("thread")).toBe(true);
    await expect(owner.settle(turn, completed)).resolves.toEqual({
      acknowledge: false,
      host: { kind: "ended" },
    });
    expect(owner.held("thread")).toBe(false);
  });
});

// Whether it has been answered by now.
async function answered<T>(promise: Promise<T>): Promise<boolean> {
  let settled = false;
  void promise.then(
    () => (settled = true),
    () => (settled = true),
  );
  await new Promise((resolve) => setImmediate(resolve));
  return settled;
}

describe("a lost answer of the remote owner", () => {
  type Step = (
    owner: RouteTurnOwner,
    turn: number,
  ) => Promise<unknown> | unknown;
  const none: Step = () => undefined;
  const claim: Step = (owner, turn) => owner.claim(turn);
  const start: Step = async (owner, turn) => {
    await owner.claim(turn);
    await owner.start(turn);
  };
  const call: Step = async (owner, turn) => {
    await start(owner, turn);
    await issue(owner, turn);
  };

  it.each<[Method, Step, Step]>([
    ["admit", none, (owner, turn) => owner.admit(turn, sha("2"))],
    ["abandon", none, (owner, turn) => owner.abandon(turn)],
    ["begin", none, claim],
    ["start", claim, (owner, turn) => owner.start(turn)],
    ["refuse", claim, (owner, turn) => owner.refuse(turn, "TASK_BUSY")],
    [
      "call",
      start,
      (owner, turn) =>
        owner.call(turn, { entropy: "1".repeat(16), digest: sha("c") }),
    ],
    [
      "output",
      call,
      (owner, turn) => owner.output(turn, replay("farol_call_x")),
    ],
    ["deliver", start, (owner, turn) => owner.deliver(turn, true)],
    ["break", start, (owner, turn) => owner.broken(turn)],
    ["finish", start, (owner, turn) => owner.finish(turn, 1)],
    ["settle", start, (owner, turn) => owner.settle(turn, completed)],
    ["lost", start, (owner, turn) => owner.end(turn, "lost", 1)],
    ["drain", start, (owner) => owner.close()],
  ])(
    "%s rejects, is not sent again and keeps the thread",
    async (method, before, step) => {
      const { owner, bridge } = remote();
      const { turn } = await admitted(owner);
      await before(owner, turn);
      const earlier = bridge.sent.length;
      bridge.scripted.set(method, lost("response_timeout"));
      await expect(Promise.resolve(step(owner, turn))).rejects.toThrow(
        "FAROL_TURN_STATE_UNKNOWN",
      );
      const since = bridge.methods().slice(earlier);
      expect(since.filter((sent) => sent === method)).toHaveLength(1);
      expect(owner.held("thread")).toBe(true);
    },
  );

  it.each(["receive", "summarize"] as const)(
    "%s rejects and keeps the thread",
    async (method) => {
      const { owner, bridge } = remote();
      bridge.scripted.set(method, lost("response_timeout"));
      await expect(
        method === "receive"
          ? owner.receive(request("a"))
          : owner.summarize("thread"),
      ).rejects.toThrow("FAROL_TURN_STATE_UNKNOWN");
      expect(owner.held("thread")).toBe(true);
    },
  );

  it("summarized rejects and keeps the thread", async () => {
    const { owner, bridge } = remote();
    await owner.summarize("thread");
    bridge.scripted.set("summarized", lost("response_timeout"));
    await expect(owner.summarized("thread")).rejects.toThrow();
    expect(owner.held("thread")).toBe(true);
  });

  it("sends nothing about a turn whose claim is not known", async () => {
    const { owner, bridge } = remote();
    const { turn } = await admitted(owner);
    bridge.scripted.set("begin", lost("response_timeout"));
    await expect(owner.claim(turn)).rejects.toThrow();
    const before = bridge.sent.length;
    await expect(owner.settle(turn, unknown)).rejects.toThrow(
      "FAROL_TURN_STATE_UNKNOWN",
    );
    expect(bridge.sent).toHaveLength(before);
    expect(owner.held("thread")).toBe(true);
  });

  it("asks Go to settle a turn whose start is not known", async () => {
    const { owner, bridge } = remote();
    const { turn } = await admitted(owner);
    await owner.claim(turn);
    bridge.scripted.set("start", lost("response_timeout"));
    await expect(owner.start(turn)).rejects.toThrow();
    bridge.scripted.set("settle", done({ acknowledge: false, host: {} }));
    await owner.settle(turn, unknown);
    expect(bridge.methods().at(-1)).toBe("settle");
  });

  // Unknown under a turn code is Go's word that it holds nothing of the turn.
  it.each(["admit", "begin", "start"] as const)(
    "%s under a turn code rejects and frees the thread",
    async (method) => {
      const { owner, bridge } = remote();
      const { turn } = await received(owner);
      if (method !== "admit") await owner.admit(turn, sha("1"));
      if (method === "start") await owner.claim(turn);
      bridge.scripted.set(method, lost("FAROL_TURN_STATE_UNKNOWN"));
      await expect(
        method === "admit"
          ? owner.admit(turn, sha("1"))
          : method === "begin"
            ? owner.claim(turn)
            : owner.start(turn),
      ).rejects.toThrow();
      expect(owner.held("thread")).toBe(false);
    },
  );
});

// Settle and end follow other calls. None of them may send one a second time.
describe("a call the remote owner sent and lost", () => {
  it.each<
    [
      string,
      Method,
      (owner: RouteTurnOwner, turn: number) => Promise<unknown>,
      (owner: RouteTurnOwner, turn: number) => Promise<unknown>,
    ]
  >([
    [
      "a refuse before the settle",
      "refuse",
      async (owner, turn) => {
        await owner.claim(turn);
        return owner.refuse(turn, "TASK_BUSY");
      },
      (owner, turn) => owner.settle(turn, unknown),
    ],
    [
      "the refuse of a settle before another",
      "refuse",
      async (owner, turn) => {
        await owner.claim(turn);
        return owner.settle(turn, unsent);
      },
      (owner, turn) => owner.settle(turn, unsent),
    ],
    [
      "a settle before another",
      "settle",
      async (owner, turn) => {
        await owner.claim(turn);
        await owner.start(turn);
        return owner.settle(turn, completed);
      },
      (owner, turn) => owner.settle(turn, completed),
    ],
    [
      "the lost of an ended host before the settle",
      "lost",
      (owner, turn) => owner.end(turn, "lost", 1),
      (owner, turn) => owner.settle(turn, unsent),
    ],
    [
      "the lost of a settle before another",
      "lost",
      (owner, turn) => owner.settle(turn, unsent),
      (owner, turn) => owner.settle(turn, unsent),
    ],
  ])("%s is sent once", async (_name, method, first, second) => {
    const { owner, bridge } = remote();
    const { turn } = await admitted(owner);
    bridge.scripted.set(method, lost("response_timeout"));
    await expect(first(owner, turn)).rejects.toThrow();
    await expect(second(owner, turn)).rejects.toThrow(
      "FAROL_TURN_STATE_UNKNOWN",
    );
    expect(bridge.methods().filter((sent) => sent === method)).toHaveLength(1);
    expect(owner.held("thread")).toBe(true);
  });

  it("a summarized is sent once", async () => {
    const { owner, bridge } = remote();
    await owner.summarize("thread");
    bridge.scripted.set("summarized", lost("response_timeout"));
    await expect(owner.summarized("thread")).rejects.toThrow();
    await expect(owner.summarized("thread")).rejects.toThrow(
      "FAROL_TURN_STATE_UNKNOWN",
    );
    expect(
      bridge.methods().filter((sent) => sent === "summarized"),
    ).toHaveLength(1);
    expect(owner.held("thread")).toBe(true);
  });

  it.each(["refuse", "settle"] as const)(
    "a refuse lost under a turn code by %s frees the thread",
    async (by) => {
      const { owner, bridge } = remote();
      const { turn } = await admitted(owner);
      await owner.claim(turn);
      bridge.scripted.set("refuse", lost("FAROL_TURN_STATE_UNKNOWN"));
      await expect(
        by === "refuse"
          ? owner.refuse(turn, "TASK_BUSY")
          : owner.settle(turn, unsent),
      ).rejects.toThrow();
      expect(owner.held("thread")).toBe(false);
    },
  );
});

describe("a refusal of the transport", () => {
  it.each([
    ["backpressure", "FAROL_PROVIDER_BUSY"],
    ["route_turn_closed", "FAROL_PROVIDER_CLOSED"],
    ["route_turn_unavailable", "FAROL_TURN_STATE_INVALID"],
  ])("of a receive under %s is %s", async (code, host) => {
    const { owner, bridge } = remote();
    bridge.scripted.set("receive", refused(code));
    await expect(owner.receive(request("a"))).resolves.toEqual({
      kind: "refused",
      code: host,
    });
    expect(owner.held("thread")).toBe(false);
  });

  it("of an admit abandons the reservation it left", async () => {
    const { owner, bridge } = remote();
    const { turn } = await received(owner);
    bridge.scripted.set("admit", refused("backpressure"));
    await expect(owner.admit(turn, sha("1"))).resolves.toEqual({
      kind: "refused",
      code: "FAROL_TURN_STATE_INVALID",
    });
    await vi.waitFor(() => expect(owner.held("thread")).toBe(false));
    expect(bridge.methods().at(-1)).toBe("abandon");
  });

  it("of a claim ends the turn that never runs", async () => {
    const { owner, bridge } = remote();
    const { turn } = await admitted(owner);
    bridge.scripted.set("begin", refused("route_turn_closed"));
    await expect(owner.claim(turn)).resolves.toEqual({
      kind: "refused",
      code: "FAROL_PROVIDER_CLOSED",
    });
    await vi.waitFor(() => expect(owner.held("thread")).toBe(false));
    expect(bridge.journal.records.size).toBe(0);
  });

  it("of a start leaves the turn claimed, which its settle refuses", async () => {
    const { owner, bridge } = remote();
    const { turn } = await admitted(owner);
    await owner.claim(turn);
    bridge.scripted.set("start", refused("backpressure"));
    await expect(owner.start(turn)).resolves.toEqual({
      kind: "refused",
      code: "FAROL_TURN_STATE_INVALID",
    });
    await owner.settle(turn, unsent);
    expect(bridge.methods().at(-1)).toBe("refuse");
    expect(owner.held("thread")).toBe(false);
  });
});

// The calls that end or free something. A transport without room ran nothing,
// so they are asked again; nothing else is.
describe("a call the transport had no room for", () => {
  type Act = () => Promise<unknown>;
  type Setup = (owner: RouteTurnOwner) => Promise<Act>;
  const claimed = async (owner: RouteTurnOwner) => {
    const { turn } = await admitted(owner);
    await owner.claim(turn);
    return turn;
  };
  const calls: [string, Method, Setup][] = [
    [
      "a refuse",
      "refuse",
      async (owner) => {
        const turn = await claimed(owner);
        return () => owner.refuse(turn, "TASK_BUSY");
      },
    ],
    [
      "a settle",
      "settle",
      async (owner) => {
        const { turn } = await started(owner);
        return () => owner.settle(turn, completed);
      },
    ],
    [
      "the refuse of a settle",
      "refuse",
      async (owner) => {
        const turn = await claimed(owner);
        return () => owner.settle(turn, unsent);
      },
    ],
    [
      "the lost of a settle",
      "lost",
      async (owner) => {
        const { turn } = await admitted(owner);
        return () => owner.settle(turn, unsent);
      },
    ],
    [
      "the lost of an ended host",
      "lost",
      async (owner) => {
        const { turn } = await admitted(owner);
        return () => owner.end(turn, "unstarted", 1);
      },
    ],
    [
      "a summarized",
      "summarized",
      async (owner) => {
        await owner.summarize("thread");
        return () => owner.summarized("thread");
      },
    ],
    [
      "an abandon",
      "abandon",
      async (owner) => {
        const { turn } = await received(owner);
        return () => owner.abandon(turn);
      },
    ],
  ];

  afterEach(() => {
    vi.useRealTimers();
  });

  // How the call ends once every pause has passed, within two seconds.
  async function run(
    method: Method,
    setup: Setup,
    script: (bridge: ReturnType<typeof scriptedBridge>) => void,
  ) {
    const { owner, bridge } = remote();
    const act = await setup(owner);
    const earlier = bridge.sent.length;
    script(bridge);
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    let end = "open";
    void act().then(
      () => (end = "done"),
      (error: Error) => (end = error.message),
    );
    await vi.advanceTimersByTimeAsync(2_000);
    return {
      end,
      held: owner.held("thread"),
      sent: bridge
        .methods()
        .slice(earlier)
        .filter((sent) => sent === method).length,
    };
  }

  describe.each(calls)("%s", (_name, method, setup) => {
    it.each(["handler_backpressure", "backpressure"])(
      "is asked again after one %s",
      async (code) => {
        await expect(
          run(method, setup, (bridge) =>
            bridge.queued.set(method, [refused(code)]),
          ),
        ).resolves.toEqual({ end: "done", held: false, sent: 2 });
      },
    );

    it("is lost after five tries and keeps the hold", async () => {
      await expect(
        run(method, setup, (bridge) =>
          bridge.always.set(method, refused("handler_backpressure")),
        ),
      ).resolves.toEqual({
        end: "FAROL_TURN_STATE_UNKNOWN",
        held: true,
        sent: 5,
      });
    });

    it("is not asked again once an answer is lost", async () => {
      await expect(
        run(method, setup, (bridge) =>
          bridge.queued.set(method, [
            refused("handler_backpressure"),
            lost("response_timeout"),
          ]),
        ),
      ).resolves.toEqual({
        end: "FAROL_TURN_STATE_UNKNOWN",
        held: true,
        sent: 2,
      });
    });

    it("is lost at once under any other transport refusal", async () => {
      await expect(
        run(method, setup, (bridge) =>
          bridge.always.set(method, refused("route_turn_closed")),
        ),
      ).resolves.toEqual({
        end: "FAROL_TURN_STATE_UNKNOWN",
        held: true,
        sent: 1,
      });
    });

    it("is not asked again after a refusal of Go", async () => {
      await expect(
        run(method, setup, (bridge) =>
          bridge.always.set(method, refused("FAROL_TURN_STATE_INVALID")),
        ),
      ).resolves.toMatchObject({ held: true, sent: 1 });
    });
  });

  it.each([
    ["admit", "abandon"],
    ["begin", "lost"],
  ] as const)(
    "frees the turn of a refused %s through backpressure",
    async (method, freeing) => {
      const { owner, bridge } = remote();
      const { turn } = await received(owner);
      if (method === "begin") await owner.admit(turn, sha("1"));
      bridge.queued.set(method, [refused("handler_backpressure")]);
      bridge.queued.set(freeing, [refused("handler_backpressure")]);
      await (method === "admit"
        ? owner.admit(turn, sha("1"))
        : owner.claim(turn));
      await vi.waitFor(() => expect(owner.held("thread")).toBe(false));
      expect(bridge.methods().filter((sent) => sent === freeing)).toHaveLength(
        2,
      );
    },
  );
});

describe("codes on the way to Go", () => {
  it("sends no code the wire does not take", async () => {
    const { owner, bridge } = remote();
    const first = await admitted(owner, "a");
    await owner.claim(first.turn);
    await owner.refuse(first.turn, "not a code");
    expect(bridge.sent.at(-1)).toEqual([
      "refuse",
      first.turn,
      "TASK_ROUTE_UNAVAILABLE",
    ]);
    const second = await started(owner, "b");
    await owner.settle(second.turn, { ...unknown, code: "lower_case" });
    expect(bridge.sent.at(-1)).toEqual([
      "settle",
      second.turn,
      { ...unknown, code: "FAROL_PROVIDER_RESULT_INVALID" },
    ]);
  });
});

describe("the Send grant of a started turn", () => {
  async function sends() {
    const { owner, bridge } = remote();
    const { turn } = await admitted(owner);
    await owner.claim(turn);
    const answer = await owner.start(turn);
    if (answer.kind !== "started") throw new Error("FIXTURE_NOT_STARTED");
    return { bridge, turn, epoch: answer.epoch!, port: answer.sends! };
  }

  it("names the turn, its epoch and the grant in the report", async () => {
    const { bridge, turn, epoch, port } = await sends();
    const permit = await port.ask();
    if (permit.kind !== "go") throw new Error("FIXTURE_NOT_GRANTED");
    await expect(permit.report("pressed")).resolves.toBe(true);
    expect(bridge.sent.slice(-2)).toEqual([
      ["grant", turn, epoch],
      ["report", turn, epoch, 1, "pressed"],
    ]);
  });

  it.each([
    [done({ permit: "cancelled", grant: 0 }), "refused"],
    [done({ permit: "spent", grant: 0 }), "refused"],
    [refused("backpressure"), "refused"],
    [lost("response_timeout"), "lost"],
  ] as const)("answers %j as %s", async (answer, kind) => {
    const { bridge, port } = await sends();
    bridge.scripted.set("grant", answer);
    await expect(port.ask()).resolves.toEqual({ kind });
  });

  it("permits nothing that was answered after the channel was lost", async () => {
    const { bridge, port } = await sends();
    let grant!: (answer: ReturnType<typeof done>) => void;
    bridge.scripted.set("grant", new Promise((resolve) => (grant = resolve)));
    const asked = port.ask();
    bridge.callbacks().lost();
    grant(done({ permit: "granted", grant: 1 }));
    await expect(asked).resolves.toEqual({ kind: "lost" });
  });

  it("asks for nothing once the channel is lost", async () => {
    const { bridge, port } = await sends();
    bridge.callbacks().lost();
    await expect(port.ask()).resolves.toEqual({ kind: "lost" });
    expect(bridge.methods()).not.toContain("grant");
  });

  it.each([
    done({ accepted: false }),
    refused("backpressure"),
    lost("response_timeout"),
  ])("says a report answered %j was not taken", async (answer) => {
    const { bridge, port } = await sends();
    const permit = await port.ask();
    if (permit.kind !== "go") throw new Error("FIXTURE_NOT_GRANTED");
    bridge.scripted.set("report", answer);
    await expect(permit.report("nothing")).resolves.toBe(false);
  });
});

describe("a Stop asked through the remote owner", () => {
  const forwarded = async (
    desktop: Partial<RouteTurnDesktop> = {},
    stopMs?: number,
  ) => {
    const stop = vi.fn(desktop.stop ?? quiet.stop);
    const { owner, bridge } = remote({ stop }, stopMs);
    await started(owner);
    const ask = (thread = "thread", epoch = 1) =>
      bridge.callbacks().stop(thread, epoch);
    return { stop, owner, bridge, ask };
  };

  it("goes to the page of the thread with its epoch and a bound", async () => {
    const { stop, ask } = await forwarded();
    await expect(ask()).resolves.toBe("cancelled");
    expect(stop).toHaveBeenCalledWith("thread", 1, expect.any(AbortSignal));
  });

  it("is not_running only for a thread this process never heard of", async () => {
    const { stop, ask } = await forwarded();
    await expect(ask("other")).resolves.toBe("not_running");
    expect(stop).not.toHaveBeenCalled();
  });

  it("is unknown for a turn whose number this process has not heard", async () => {
    const { stop, ask, owner } = await forwarded();
    await expect(ask("thread", 2)).resolves.toBe("outcome_unknown");
    await received(owner, "b", "quiet");
    await expect(ask("quiet", 1)).resolves.toBe("outcome_unknown");
    expect(stop).not.toHaveBeenCalled();
  });

  it("is unknown when the page fails", async () => {
    const { ask } = await forwarded({
      stop: async () => {
        throw new Error("PAGE_GONE");
      },
    });
    await expect(ask()).resolves.toBe("outcome_unknown");
  });

  it("ends when its bound ends", async () => {
    const { ask, stop } = await forwarded(
      { stop: () => new Promise(() => undefined) },
      10,
    );
    await expect(ask()).resolves.toBe("outcome_unknown");
    expect(stop.mock.calls[0]![2].aborted).toBe(true);
  });
});

describe("an end Go decided", () => {
  it("reaches the listener for a turn this process holds", async () => {
    const { owner, bridge } = remote();
    const heard: unknown[][] = [];
    owner.watch((...ended) => heard.push(ended));
    const { turn } = await started(owner);
    bridge.callbacks().ended(turn, 1, "FAROL_TURN_EXPIRED");
    bridge.callbacks().ended(turn + 1, 1, "FAROL_TURN_EXPIRED");
    expect(heard).toEqual([[turn, 1, "FAROL_TURN_EXPIRED"]]);
    // Its page still runs, and its thread stays held until that returns.
    expect(owner.held("thread")).toBe(true);
    const before = bridge.sent.length;
    await owner.end(turn, "lost", 1);
    expect(bridge.sent).toHaveLength(before);
  });

  it("frees a turn no page was asked for", async () => {
    const { owner, bridge } = remote();
    const { turn } = await admitted(owner);
    bridge.callbacks().ended(turn, 1, "FAROL_TURN_EXPIRED");
    expect(owner.held("thread")).toBe(false);
  });

  it("ends every open host side as unknown once another process decides", async () => {
    const { owner, bridge } = remote();
    const { turn } = await started(owner);
    const { turn: ended } = await started(owner, "b", "other");
    bridge.callbacks().ended(ended, 1, "FAROL_TURN_EXPIRED");
    const heard: unknown[][] = [];
    owner.watch((...end) => heard.push(end));
    const before = bridge.sent.length;
    owner.retire();
    owner.retire();
    expect(heard).toEqual([[turn, 1, "FAROL_TURN_STATE_UNKNOWN"]]);
    await expect(owner.receive(request("c"))).rejects.toThrow(
      "FAROL_TURN_STATE_UNKNOWN",
    );
    expect(bridge.sent).toHaveLength(before);
  });

  it("passes a changed task file on", () => {
    const tasksChanged = vi.fn();
    const { bridge } = remote({ tasksChanged });
    bridge.callbacks().tasksChanged();
    expect(tasksChanged).toHaveBeenCalledTimes(1);
    expect(bridge.poll).toHaveBeenCalledTimes(1);
  });
});

describe("the close of the remote owner", () => {
  it("tells Go before it waits for any answer", async () => {
    const { owner, bridge } = remote();
    await started(owner, "a");
    await started(owner, "b", "other");
    bridge.scripted.set("drain", new Promise(() => undefined));
    const closing = owner.close();
    expect(bridge.methods().slice(-3)).toEqual(["drain", "lost", "lost"]);
    expect(await answered(closing)).toBe(false);
  });
});

// The adapter over each owner: it asks neither which one it is.
const TOOL = {
  type: "function",
  name: "exec_command",
  description: "Run one command.",
  parameters: {
    type: "object",
    properties: { cmd: { type: "string", minLength: 1 } },
    required: ["cmd"],
    additionalProperties: false,
  },
  strict: true,
};

const TOKEN = "remote-owner-test-token";

function body(turn: string, input: readonly unknown[]) {
  return {
    model: "chatgpt",
    stream: true,
    input,
    tools: [TOOL],
    client_metadata: {
      session_id: "thread",
      thread_id: "thread",
      turn_id: turn,
      root_turn_id: turn,
    },
  };
}

const message = (text: string) => ({
  type: "message",
  role: "user",
  content: [{ type: "input_text", text }],
});

describe("the provider over either owner", () => {
  let runtime: CodexChatGptProviderRuntime | undefined;
  afterEach(async () => {
    await runtime?.close();
    runtime = undefined;
  });

  async function serve(
    owner: RouteTurnOwner,
    run: CodexChatGptConversation["run"],
  ) {
    runtime = await startCodexChatGptProvider({
      ready: () => true,
      model: "chatgpt",
      token: TOKEN,
      owner,
      conversation: { run },
    });
    return async (
      turn: string,
      input: readonly unknown[] = [message("go")],
    ) => {
      const response = await fetch(`${runtime!.baseUrl}/v1/responses`, {
        method: "POST",
        headers: {
          authorization: `Bearer ${TOKEN}`,
          "content-type": "application/json",
        },
        body: JSON.stringify(body(turn, input)),
      });
      return { status: response.status, text: await response.text() };
    };
  }

  const twoRounds: CodexChatGptConversation["run"] = async (_input, heard) => {
    await heard.turn.claim();
    await heard.turn.start();
    const output = await heard.onToolCall({
      name: "exec_command",
      namespace: null,
      arguments: { cmd: "list" },
    } as unknown as Parameters<typeof heard.onToolCall>[0]);
    await heard.onTextDelta({
      sequence: 1,
      delta: output,
      text: output,
      observedCharacters: output.length,
    });
    return {
      state: "completed",
      code: null,
      outputText: output,
      observedProvider: "chatgpt-web",
      observedModel: null,
      observedMode: null,
    };
  };

  async function bothRounds(owner: RouteTurnOwner) {
    const post = await serve(owner, twoRounds);
    const first = await post("turn");
    const item = first.text
      .split("\n")
      .filter((line) => line.startsWith("data: "))
      .map((line) => JSON.parse(line.slice(6)) as Record<string, unknown>)
      .map((event) => event.item as Record<string, unknown> | undefined)
      .filter((found) => found?.type === "function_call")
      .at(-1)!;
    const second = await post("turn", [
      item,
      {
        type: "function_call_output",
        call_id: item.call_id,
        output: "listed",
      },
    ]);
    expect([first.status, second.status]).toEqual([200, 200]);
    expect(second.text).toContain("event: response.completed");
    expect(second.text).toContain("listed");
  }

  it("serves two rounds over the local owner", async () => {
    const { owner } = local();
    await bothRounds(owner);
    expect(owner.held("thread")).toBe(false);
  });

  it("serves two rounds over the remote owner and finishes each", async () => {
    const { owner, bridge } = remote();
    await bothRounds(owner);
    await vi.waitFor(() =>
      expect(bridge.sent.filter(([method]) => method === "finish")).toEqual([
        ["finish", 1, 1],
        ["finish", 1, 2],
      ]),
    );
    expect(owner.held("thread")).toBe(false);
  });

  it("fails the response of the round Go ended, and no earlier one's news does", async () => {
    const { owner, bridge } = remote();
    let release!: () => void;
    const page = new Promise<void>((resolve) => (release = resolve));
    const post = await serve(owner, async (input, heard) => {
      await heard.turn.claim();
      await heard.turn.start();
      await page;
      return twoRounds(input, heard);
    });
    const response = post("turn");
    await vi.waitFor(() => expect(bridge.methods()).toContain("start"));
    bridge.callbacks().ended(1, 0, "FAROL_PROVIDER_CLOSED");
    expect(await answered(response)).toBe(false);
    bridge.callbacks().ended(1, 1, "FAROL_TURN_EXPIRED");
    expect((await response).text).toContain("FAROL_TURN_EXPIRED");
    release();
  });

  it("sends a lost refuse once and tells the host the outcome is unknown", async () => {
    const { owner, bridge } = remote();
    bridge.scripted.set("refuse", lost("response_timeout"));
    // The task's page was not admitted.
    const post = await serve(owner, async (_input, heard) => {
      await heard.turn.claim();
      await heard.turn.refuse("TASK_CAPACITY_REACHED");
      return {
        state: "failed_before_submit",
        code: "TASK_CAPACITY_REACHED",
        outputText: "",
        observedProvider: null,
        observedModel: null,
        observedMode: null,
      };
    });
    const { text } = await post("turn");
    expect(text).toContain("FAROL_TURN_STATE_UNKNOWN");
    expect(text).not.toContain("TASK_CAPACITY_REACHED");
    expect(bridge.methods().filter((sent) => sent === "refuse")).toHaveLength(
      1,
    );
    expect(owner.held("thread")).toBe(true);
  });

  it("answers a request that finds no tasks as not open, and holds no thread", async () => {
    const { owner, bridge } = remote();
    bridge.scripted.set("receive", refused("TASK_STATE_UNAVAILABLE"));
    const post = await serve(owner, vi.fn());

    const answer = await post("turn");

    expect(answer.status).toBe(503);
    expect(answer.text).toContain("TASK_STATE_UNAVAILABLE");
    expect(owner.held("thread")).toBe(false);
  });

  it("leaves a running page running when the channel is lost, and ends it unknown", async () => {
    const { owner, bridge } = remote();
    let release!: () => void;
    const page = new Promise<void>((resolve) => (release = resolve));
    const permits: string[] = [];
    const post = await serve(owner, async (_input, heard) => {
      await heard.turn.claim();
      const start = await heard.turn.start();
      await page;
      if (start.kind === "started") {
        permits.push((await start.sends!.ask()).kind);
      }
      return {
        state: "completed",
        code: null,
        outputText: "",
        observedProvider: "chatgpt-web",
        observedModel: null,
        observedMode: null,
      };
    });
    const response = post("turn");
    await vi.waitFor(() => expect(bridge.methods()).toContain("start"));
    bridge.cut();
    const sent = bridge.sent.length;
    expect(await answered(response)).toBe(false);
    // No new turn.
    await expect(post("other")).resolves.toMatchObject({ status: 409 });
    release();
    const { text } = await response;
    expect(text).toContain("FAROL_TURN_STATE_UNKNOWN");
    expect(permits).toEqual(["lost"]);
    expect(bridge.sent).toHaveLength(sent);
    expect(owner.held("thread")).toBe(true);
  });
});

describe("a turn refused before its claim", () => {
  it.each(["end", "close"] as const)(
    "has its lost host sent once with %s beside it, and stays held if unheard",
    async (other) => {
      const { bridge, owner } = remote();
      const { turn, round } = await admitted(owner);
      let answer!: (value: ReturnType<typeof lost>) => void;
      bridge.scripted.set("lost", new Promise((resolve) => (answer = resolve)));

      const settled = owner.settle(turn, unsent);
      const beside =
        other === "end" ? owner.end(turn, "lost", round) : owner.close();
      answer(lost("response_timeout"));

      await expect(settled).rejects.toThrow("FAROL_TURN_STATE_UNKNOWN");
      await beside;
      expect(bridge.methods().filter((method) => method === "lost")).toEqual([
        "lost",
      ]);
      expect(owner.held("thread")).toBe(true);
    },
  );
});

describe("the Start of a turn", () => {
  it("is not sent for a turn that was not claimed or is being refused", async () => {
    const { bridge, owner } = remote();
    const { turn } = await admitted(owner);
    const refusal = { kind: "refused", code: "FAROL_TURN_STATE_INVALID" };
    await expect(owner.start(turn)).resolves.toEqual(refusal);
    await owner.claim(turn);
    bridge.scripted.set("refuse", lost("response_timeout"));
    await expect(owner.refuse(turn, "TASK_STATE_UNAVAILABLE")).rejects.toThrow(
      "FAROL_TURN_STATE_UNKNOWN",
    );
    await expect(owner.start(turn)).resolves.toEqual(refusal);
    expect(bridge.methods()).not.toContain("start");
  });
});

describe("the Cancel of a started turn", () => {
  it.each([
    [done({ stop: "page_changed" }), "page_changed"],
    [lost("request_timeout"), "outcome_unknown"],
    [refused("backpressure"), "unavailable"],
  ] as const)("answers %o as %s, and asks once", async (answer, result) => {
    const { bridge, owner } = remote();
    await started(owner);
    bridge.scripted.set("cancel", answer);

    await expect(owner.cancel("thread", 1)).resolves.toBe(result);

    expect(bridge.sent.filter(([method]) => method === "cancel")).toEqual([
      ["cancel", "thread", 1],
    ]);
  });

  it("sends no second Cancel for a turn whose answer was lost", async () => {
    const { bridge, owner } = remote();
    await started(owner);
    bridge.scripted.set("cancel", lost("request_timeout"));

    await expect(owner.cancel("thread", 1)).resolves.toBe("outcome_unknown");
    await expect(owner.cancel("thread", 1)).resolves.toBe("outcome_unknown");
    // A later turn's Cancel is its own.
    await owner.cancel("thread", 2);

    expect(bridge.sent.filter(([method]) => method === "cancel")).toEqual([
      ["cancel", "thread", 1],
      ["cancel", "thread", 2],
    ]);
  });

  it("names no turn, then an admitting one, then its epoch, then none", async () => {
    const { owner } = remote();
    const { turn } = await admitted(owner);
    expect(owner.turn("thread")).toBe("none");
    const claim = owner.claim(turn);
    expect(owner.turn("thread")).toBe("admitting");
    await claim;
    expect(owner.turn("thread")).toBe("admitting");
    await owner.start(turn);
    expect(owner.turn("thread")).toBe(1);
    expect(owner.turn("another")).toBe("none");
    await owner.settle(turn, completed);
    expect(owner.turn("thread")).toBe("none");
  });

  it.each(["begin", "start"] as const)(
    "keeps a turn whose %s was lost as one Go may run",
    async (method) => {
      const { bridge, owner } = remote();
      const { turn } = await admitted(owner);
      if (method === "start") await owner.claim(turn);
      bridge.scripted.set(method, lost("request_timeout"));
      await expect(
        method === "begin" ? owner.claim(turn) : owner.start(turn),
      ).rejects.toThrow("FAROL_TURN_STATE_UNKNOWN");
      // A claim not answered names no turn; a start not answered was claimed
      // under its number.
      expect(owner.turn("thread")).toBe(method === "begin" ? "admitting" : 1);
    },
  );

  it.each(["begin", "start"] as const)(
    "names no turn Go proved it does not hold at %s",
    async (method) => {
      const { bridge, owner } = remote();
      const { turn } = await admitted(owner);
      if (method === "start") await owner.claim(turn);
      bridge.scripted.set(method, lost("FAROL_TURN_STATE_UNKNOWN"));
      await expect(
        method === "begin" ? owner.claim(turn) : owner.start(turn),
      ).rejects.toThrow("FAROL_TURN_STATE_UNKNOWN");
      expect(owner.turn("thread")).toBe("none");
    },
  );
});
