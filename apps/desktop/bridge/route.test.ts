import { describe, expect, it, vi } from "vitest";
import type { Client } from "./client.ts";
import { BridgeError, RequestNotSentError } from "./errors.ts";
import {
  RouteTurnBridge,
  type RouteAnswer,
  type RouteTurnCallbacks,
} from "./route.ts";
import type { Json } from "./wire.ts";

// What the bridge sends and how it reads what comes back, over a scripted
// channel. tests/contract/route-turn.test.ts holds it to the Go service.

const context = { profileId: "profile", backendGeneration: "generation" };
const sum = "a".repeat(64);
const callId = `farol_call_${"b".repeat(32)}`;

type Reply =
  | Readonly<{ status?: string; code?: string; data?: Json }>
  | Error
  // An answer to a request that is not this one.
  | "foreign";
type Sent = Readonly<{
  method: string;
  body: Json;
  operationId: string | undefined;
}>;

function channel(
  reply: (method: string, body: Json) => Reply | Promise<Reply>,
) {
  const sent: Sent[] = [];
  const client = {
    get verifiedContext() {
      return context;
    },
    async request(
      method: string,
      body: Json,
      options: { id: string; operationId?: string; timeoutMs: number },
    ) {
      sent.push({ method, body, operationId: options.operationId });
      expect(options.timeoutMs).toBe(30_000);
      const answer = await reply(method, body);
      if (answer instanceof Error) throw answer;
      return {
        requestId: answer === "foreign" ? "other" : options.id,
        operationId: options.operationId,
        context,
        status: "ok",
        data: {},
        ...(answer === "foreign" ? {} : answer),
      };
    },
  } as unknown as Pick<Client, "request" | "verifiedContext">;
  return { client, sent };
}

function callbacks(stop: RouteTurnCallbacks["stop"] = async () => "cancelled") {
  const seen: string[] = [];
  const set: RouteTurnCallbacks = {
    stop: (thread, epoch) => {
      seen.push(`stop ${thread} ${epoch}`);
      return stop(thread, epoch);
    },
    ended: (turn, round, code) => seen.push(`ended ${turn} ${round} ${code}`),
    tasksChanged: () => seen.push("tasksChanged"),
    lost: () => seen.push("lost"),
  };
  return { set, seen };
}

const replay = {
  key: sum,
  binding: sum,
  unreadable: false,
  calls: [{ id: callId, digest: sum }],
  outputs: [{ id: callId, digest: null }],
};
const page = { state: "completed", code: null, matches: true } as const;

// Each method, its request body, a valid answer and what the caller gets.
const methods: readonly [
  name: string,
  call: (bridge: RouteTurnBridge) => Promise<RouteAnswer<unknown>>,
  body: Json,
  data: Json,
  value: unknown,
][] = [
  [
    "receive",
    (bridge) =>
      bridge.receive({
        thread: "t",
        key: sum,
        binding: sum,
        mentions: [
          { id: "call_1", call: true },
          { id: callId, call: false },
          { id: callId, call: true },
        ],
      }),
    {
      thread: "t",
      key: sum,
      binding: sum,
      mentions: [{ id: callId, call: true }],
    },
    { turn: "1", round: "2", continuation: false },
    { turn: 1, round: 2, continuation: false },
  ],
  ["admit", (b) => b.admit(1, sum), { turn: "1", intent: sum }, {}, null],
  ["abandon", (b) => b.abandon(1), { turn: "1" }, {}, null],
  [
    "begin",
    (b) => b.begin(1),
    { turn: "1" },
    { epoch: "4", admission: "a" },
    { epoch: 4, admission: "a" },
  ],
  ["start", (b) => b.start(1), { turn: "1" }, { epoch: "4" }, { epoch: 4 }],
  [
    "refuse",
    (b) => b.refuse(1, "ROUTE_B_REFUSED"),
    { turn: "1", code: "ROUTE_B_REFUSED" },
    { host: "failed", code: "ROUTE_B_REFUSED" },
    { kind: "failed", code: "ROUTE_B_REFUSED" },
  ],
  [
    "call",
    (b) => b.call(1, "request", sum),
    { turn: "1", request: "request", digest: sum },
    { callId },
    { callId },
  ],
  [
    "output",
    (b) => b.output(1, replay),
    {
      turn: "1",
      key: sum,
      binding: sum,
      unreadable: false,
      calls: [{ id: callId, digest: sum }],
      outputs: [{ id: callId }],
    },
    { callId, round: "3", host: "completed" },
    { callId, round: 3, verdict: { kind: "completed" } },
  ],
  ["finish", (b) => b.finish(1, 2), { turn: "1", round: "2" }, {}, null],
  ["deliver", (b) => b.deliver(1, true), { turn: "1", answer: true }, {}, null],
  ["break", (b) => b.break(1), { turn: "1" }, {}, null],
  [
    "grant",
    (b) => b.grant(1, 4),
    { turn: "1", epoch: "4" },
    { permit: "granted", grant: "9" },
    { permit: "granted", grant: 9 },
  ],
  [
    "report",
    (b) => b.report(1, 4, 9, "pressed"),
    { turn: "1", epoch: "4", grant: "9", activation: "pressed" },
    { accepted: true },
    { accepted: true },
  ],
  [
    "settle",
    (b) => b.settle(1, page),
    { turn: "1", page: "completed", matches: true },
    { host: "waiting", acknowledge: true },
    { acknowledge: true, host: { kind: "waiting" } },
  ],
  [
    "lost",
    (b) => b.lost(1, 2),
    { turn: "1", round: "2" },
    { ended: false },
    { ended: false, code: null, callId: null },
  ],
  [
    "cancel",
    (b) => b.cancel("t", 4),
    { thread: "t", epoch: "4" },
    { stop: "not_running" },
    { stop: "not_running" },
  ],
  [
    "summarize",
    (b) => b.summarize("t"),
    { thread: "t" },
    { summary: "7" },
    { summary: 7 },
  ],
  [
    "summarized",
    (b) => b.summarized("t", 7),
    { thread: "t", summary: "7" },
    {},
    null,
  ],
  [
    "inspect",
    (b) => b.inspect("t"),
    { thread: "t" },
    { held: true, epoch: "4", active: 1 },
    { held: true, epoch: 4, active: 1 },
  ],
  ["drain", (b) => b.drain(), {}, { owing: true }, { owing: true }],
];

const changes = ["begin", "start", "refuse", "settle", "lost", "cancel"];

describe("route turn bridge", () => {
  it.each(methods)(
    "%s sends one request and reads its answer",
    async (name, call, body, data, value) => {
      const { client, sent } = channel(() => ({ data }));
      const { set, seen } = callbacks();
      const answer = await call(new RouteTurnBridge(client, set));
      expect(answer).toStrictEqual({ status: "done", value });
      expect(sent).toHaveLength(1);
      expect(sent[0]).toMatchObject({ method: `chat.route.${name}`, body });
      // A read carries no operation identity.
      expect(sent[0]!.operationId === undefined).toBe(name === "inspect");
      expect(seen).toEqual(changes.includes(name) ? ["tasksChanged"] : []);
    },
  );

  // The mutant that resends a lost call fails here.
  it.each(methods)(
    "%s is lost, and never sent again, without a valid answer",
    async (name, call) => {
      const failures: Reply[] = [
        { status: "unknown", code: "owner_outcome_unknown" },
        { data: { unexpected: true } },
        new BridgeError("unknown", "bridge_timeout"),
        new Error("broken pipe"),
        "foreign",
      ];
      for (const failure of failures) {
        const { client, sent } = channel(() => failure);
        const { set, seen } = callbacks();
        const bridge = new RouteTurnBridge(client, set);
        expect((await call(bridge)).status).toBe("lost");
        expect(sent).toHaveLength(1);
        expect(seen).toEqual(changes.includes(name) ? ["tasksChanged"] : []);
        // It does not end the bridge: the next call is sent.
        await bridge.drain();
        expect(sent).toHaveLength(2);
      }
    },
  );

  it("reads a refusal as certain, with the reason of a continuation", async () => {
    const replies: [Reply, RouteAnswer<never>][] = [
      [
        { status: "refused", code: "FAROL_PROVIDER_BUSY" },
        { status: "refused", code: "FAROL_PROVIDER_BUSY" },
      ],
      [
        {
          status: "refused",
          code: "FAROL_CONTINUATION_INVALID",
          data: { reason: "FAROL_CONTINUATION_OUTPUT_INVALID" },
        },
        {
          status: "refused",
          code: "FAROL_CONTINUATION_INVALID",
          reason: "FAROL_CONTINUATION_OUTPUT_INVALID",
        },
      ],
      [
        { status: "unavailable", code: "route_turn_unavailable" },
        { status: "refused", code: "route_turn_unavailable" },
      ],
      [new RequestNotSentError(), { status: "refused", code: "backpressure" }],
      [
        new BridgeError("unavailable", "bridge_closed"),
        { status: "refused", code: "bridge_closed" },
      ],
    ];
    for (const [reply, want] of replies) {
      const { client } = channel(() => reply);
      const bridge = new RouteTurnBridge(client, callbacks().set);
      expect(await bridge.output(1, replay)).toEqual(want);
    }
  });

  it("sends nothing it can see is invalid, and takes no count it cannot hold", async () => {
    const { client, sent } = channel(() => ({
      data: { summary: "18446744073709551615" },
    }));
    const bridge = new RouteTurnBridge(client, callbacks().set);
    expect(await bridge.refuse(1, "lower case")).toEqual({
      status: "refused",
      code: "invalid_request",
    });
    expect(sent).toEqual([]);
    expect((await bridge.summarize("t")).status).toBe("lost");
  });

  it("settles only after the turn's report was answered", async () => {
    let answerReport = (): void => {};
    const reported = new Promise<Reply>((resolve) => {
      answerReport = () => resolve({ data: { accepted: true } });
    });
    const { client, sent } = channel((method) =>
      method === "chat.route.report"
        ? reported
        : { data: { host: "ended", acknowledge: false } },
    );
    const bridge = new RouteTurnBridge(client, callbacks().set);
    const report = bridge.report(1, 1, 1, "pressed");
    const settle = bridge.settle(1, page);
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(sent.map((item) => item.method)).toEqual(["chat.route.report"]);
    answerReport();
    await report;
    expect((await settle).status).toBe("done");
    expect(sent.map((item) => item.method)).toEqual([
      "chat.route.report",
      "chat.route.settle",
    ]);
  });
});

// A channel whose polls are answered from a list; after it a poll fails, or,
// kept open, stays out.
function polled(items: Json[], open = false) {
  return channel((method) => {
    if (method !== "chat.route.next") return {};
    const data = items.shift();
    if (data !== undefined) return { data };
    return open
      ? new Promise<Reply>(() => {})
      : { status: "refused", code: "route_next_busy" };
  });
}

const settled = () => new Promise((resolve) => setTimeout(resolve, 0));

const answered = (sent: readonly Sent[]) =>
  sent
    .filter((item) => item.method === "chat.route.stopped")
    .map((i) => i.body);

describe("route turn bridge polling", () => {
  it("hands each Stop and end to its callback and then ends the lost channel", async () => {
    const stop = { stop: { request: "1", thread: "t", epoch: "4" } };
    const { client, sent } = polled([
      {},
      stop,
      // The same Stop twice asks the page once.
      stop,
      { ended: { turn: "5", round: "6", code: "FAROL_TURN_EXPIRED" } },
    ]);
    const { set, seen } = callbacks();
    const bridge = new RouteTurnBridge(client, set);
    const polling = bridge.poll();
    // A second poll of one bridge does nothing: Go has one consumer.
    await bridge.poll();
    await polling;
    await settled();
    expect(seen).toEqual([
      "stop t 4",
      "ended 5 6 FAROL_TURN_EXPIRED",
      "tasksChanged",
      "lost",
    ]);
    expect(answered(sent)).toEqual([{ request: "1", evidence: "cancelled" }]);
    const before = sent.length;
    expect(await bridge.drain()).toEqual({
      status: "lost",
      code: "route_turn_channel_lost",
    });
    await bridge.poll();
    expect(sent).toHaveLength(before);
    expect(seen.filter((item) => item === "lost")).toHaveLength(1);
  });

  it("reads the tasks again for a change no call announced", async () => {
    const { client } = polled([{ changed: true }, { changed: true }], true);
    const { set, seen } = callbacks();
    void new RouteTurnBridge(client, set).poll();
    await settled();
    expect(seen).toEqual(["tasksChanged", "tasksChanged"]);
  });

  it("keeps nothing for a long run of Stops and answers each once", async () => {
    const stops = Array.from({ length: 2_000 }, (_, i) => ({
      stop: { request: String(i + 1), thread: "t", epoch: "1" },
    }));
    // Each is handed out twice.
    const { client, sent } = polled(
      stops.flatMap((item) => [item, item]),
      true,
    );
    const bridge = new RouteTurnBridge(client, callbacks().set);
    void bridge.poll();
    await expect.poll(() => answered(sent).length).toBe(stops.length);
    await settled();
    expect(answered(sent)).toHaveLength(stops.length);
    // No collection of the bridge grows with the Stops.
    for (const field of Object.values(bridge)) {
      if (field instanceof Set || field instanceof Map) {
        expect(field.size).toBe(0);
      }
    }
  });

  it("answers outcome_unknown for a Stop that throws", async () => {
    const { client, sent } = polled(
      [{ stop: { request: "2", thread: "t", epoch: "1" } }],
      true,
    );
    const { set } = callbacks(async () => {
      throw new Error("no page");
    });
    void new RouteTurnBridge(client, set).poll();
    await settled();
    expect(answered(sent)).toEqual([
      { request: "2", evidence: "outcome_unknown" },
    ]);
  });

  it("keeps polling while a Stop is out", async () => {
    let release = (): void => {};
    const held = new Promise<"page_changed">((resolve) => {
      release = () => resolve("page_changed");
    });
    const { client, sent } = polled(
      [
        { stop: { request: "3", thread: "t", epoch: "1" } },
        { ended: { turn: "1", round: "2", code: "FAROL_PROVIDER_CLOSED" } },
      ],
      true,
    );
    const { set, seen } = callbacks(() => held);
    void new RouteTurnBridge(client, set).poll();
    await settled();
    expect(seen).toContain("ended 1 2 FAROL_PROVIDER_CLOSED");
    expect(answered(sent)).toEqual([]);
    release();
    await settled();
    expect(answered(sent)).toEqual([
      { request: "3", evidence: "page_changed" },
    ]);
  });

  const busy = { status: "unavailable", code: "handler_backpressure" };

  it("asks again for a poll that was not run, and keeps the channel", async () => {
    const replies: Reply[] = [
      busy,
      { data: { ended: { turn: "1", round: "2", code: "X" } } },
    ];
    const { client, sent } = channel(
      () => replies.shift() ?? new Promise<Reply>(() => {}),
    );
    const { set, seen } = callbacks();
    void new RouteTurnBridge(client, set).poll();

    await vi.waitFor(() => expect(sent).toHaveLength(3));
    expect(seen).toContain("ended 1 2 X");
    expect(seen).not.toContain("lost");
  });

  it("gives the channel up after a few polls that were not run", async () => {
    vi.useFakeTimers();
    try {
      const { client, sent } = channel(() => busy);
      const { set, seen } = callbacks();
      const polling = new RouteTurnBridge(client, set).poll();
      await vi.advanceTimersByTimeAsync(2_000);
      await polling;
      expect([sent.length, seen]).toEqual([5, ["lost"]]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("ends a pause between polls at close, without calling the channel lost", async () => {
    vi.useFakeTimers();
    try {
      const { client, sent } = channel(() => busy);
      const { set, seen } = callbacks();
      const bridge = new RouteTurnBridge(client, set);
      void bridge.poll();
      await vi.advanceTimersByTimeAsync(0);
      // No timer is advanced: close itself ends the wait.
      await bridge.close();
      expect([sent.length, seen]).toEqual([1, []]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("stops after the poll that is out, without calling the channel lost", async () => {
    let release = (): void => {};
    const first = new Promise<Reply>((resolve) => {
      release = () =>
        resolve({
          data: {
            ended: { turn: "1", round: "2", code: "FAROL_TURN_EXPIRED" },
          },
        });
    });
    const { client, sent } = channel(() => first);
    const { set, seen } = callbacks();
    const bridge = new RouteTurnBridge(client, set);
    const polling = bridge.poll();
    let closed = false;
    void bridge.close().then(() => (closed = true));
    await settled();
    // Closing is over only with the poll that is out.
    expect(closed).toBe(false);
    release();
    await polling;
    await settled();
    expect(closed).toBe(true);
    // The item had been handed out, so it is still taken.
    expect(seen).toEqual(["ended 1 2 FAROL_TURN_EXPIRED", "tasksChanged"]);
    expect(sent).toHaveLength(1);
  });
});
