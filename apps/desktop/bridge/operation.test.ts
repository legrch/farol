import { describe, expect, it, vi } from "vitest";
import { BridgeError, type Client, RequestNotSentError } from "./client.ts";
import { OperationLedgerBridge } from "./operation.ts";
import type { Json, Outcome } from "./wire.ts";

// The client over a scripted core: each call takes the next queued reply and is
// kept. No process or file is involved; the real Go service answers this bridge
// in tests/integration/chat-operation-ledger.test.ts.

const context = { profileId: "profile", backendGeneration: "1" };
const id = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90";
const other = "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a";
const stamp = "2026-12-23T00:00:00.000Z";

const held = (fields: Record<string, Json> = {}) => ({
  operationId: id,
  kind: "readonly",
  phase: "prepared",
  createdAt: stamp,
  updatedAt: stamp,
  ...fields,
});
const ok = (data: unknown): Partial<Outcome> => ({ data: data as Json });

function core(...replies: (Partial<Outcome> | Error)[]) {
  const calls: { method: string; body: Json; effect: boolean }[] = [];
  let lost: BridgeError | undefined;
  const client: Pick<Client, "request" | "verifiedContext"> = {
    get verifiedContext() {
      if (lost) throw lost;
      return context;
    },
    async request(method, body, options = {}) {
      calls.push({ method, body, effect: options.operationId !== undefined });
      const reply = replies.length > 1 ? replies.shift()! : replies[0]!;
      if (reply instanceof Error) throw reply;
      return {
        status: "ok",
        requestId: options.id!,
        context,
        ...(options.operationId === undefined
          ? {}
          : { operationId: options.operationId }),
        ...reply,
      };
    },
  };
  return {
    calls,
    bridge: new OperationLedgerBridge(client),
    lose: () => {
      lost = new BridgeError("unavailable", "backend_unavailable");
    },
  };
}

const failed = "CHATGPT_TASK_JOURNAL_FAILED";

describe("the operation ledger bridge", () => {
  it("answers done with the record in the file's shape", async () => {
    const result = {
      state: "completed",
      deltaCount: "2",
      observedCharacters: "9007199254740991",
      attachmentCount: "1",
      totalBytes: "3",
    };
    const c = core(ok(held({ phase: "result_retained", result })));
    expect(
      await c.bridge.retain(
        null,
        id,
        {
          state: "completed",
          code: null,
          deltaCount: 2,
          observedCharacters: 9007199254740991,
          attachmentCount: 1,
          totalBytes: 3,
          stagingCleanup: null,
        },
        false,
      ),
    ).toEqual({
      status: "done",
      value: {
        ...held({ phase: "result_retained" }),
        schema: 1,
        result: {
          state: "completed",
          code: null,
          deltaCount: 2,
          observedCharacters: 9007199254740991,
          attachmentCount: 1,
          totalBytes: 3,
          stagingCleanup: null,
        },
      },
    });
    expect(c.calls).toEqual([
      {
        method: "chat.operation.retain",
        body: { operationId: id, beforeDispatch: false, result },
        effect: true,
      },
    ]);
  });

  it("reads without an operation identity and names an attempt", async () => {
    const c = core(ok({}), ok({ record: held() }));
    expect(await c.bridge.read(null)).toEqual({ status: "done", value: null });
    expect(await c.bridge.read(id)).toMatchObject({ status: "done" });
    expect(c.calls.map((call) => [call.body, call.effect])).toEqual([
      [{}, false],
      [{ attempt: id }, false],
    ]);
  });

  const each = {
    prepare: (b: OperationLedgerBridge) => b.prepare(null, id, "readonly"),
    intent: (b: OperationLedgerBridge) => b.intent(null, id),
    acknowledge: (b: OperationLedgerBridge) => b.acknowledge(null, id),
    discard: (b: OperationLedgerBridge) => b.discard(id, id),
    recover: (b: OperationLedgerBridge) => b.recover(false, false),
    read: (b: OperationLedgerBridge) => b.read(null),
  };

  it.each(Object.entries(each))(
    "keeps the class of every %s answer",
    async (name, call) => {
      const cases: [Partial<Outcome> | Error, string, string][] = [
        [{ status: "refused", code: "X" }, "refused", "X"],
        [{ status: "unavailable", code: "X" }, "refused", "X"],
        [{ status: "unknown", code: "X" }, "unknown", "X"],
        [
          new RequestNotSentError("request_deadline_expired"),
          "refused",
          failed,
        ],
        [new BridgeError("refused", "unknown_method"), "refused", failed],
        [new BridgeError("unavailable", "gone"), "refused", failed],
        [new BridgeError("unknown", "response_timeout"), "unknown", failed],
        [new Error("anything"), "unknown", failed],
        [ok({ nonsense: true }), "unknown", failed],
        [{ requestId: "crossed" }, "unknown", failed],
      ];
      for (const [reply, status, code] of cases) {
        const c = core(reply);
        expect(await call(c.bridge), name).toEqual({ status, code });
        expect(c.calls).toHaveLength(1);
      }
    },
  );

  it("refuses a record that was not asked for as unproven", async () => {
    for (const record of [
      held({ operationId: other }),
      held({ createdAt: "yesterday" }),
    ])
      expect(
        await core(ok(record)).bridge.prepare(null, id, "readonly"),
      ).toEqual({ status: "unknown", code: failed });
    expect(
      await core(ok(held({ kind: "attachment" }))).bridge.acknowledge(id, id),
    ).toEqual({ status: "unknown", code: failed });
  });

  // Each command ends in one phase; a done answer in another proves nothing.
  const completed = {
    state: "completed",
    deltaCount: "0",
    observedCharacters: "0",
    attachmentCount: "0",
    totalBytes: "0",
  };
  const retained = { phase: "result_retained", result: completed };
  const sent = {
    state: "completed",
    code: null,
    deltaCount: 0,
    observedCharacters: 0,
  } as const;
  const ends = {
    prepare: [
      each.prepare,
      held(),
      [
        held({ phase: "dispatch_intent" }),
        held(retained),
        held({ result: completed }),
        held({ kind: "attachment" }),
      ],
    ],
    intent: [
      each.intent,
      { granted: true, record: held({ phase: "dispatch_intent" }) },
      [
        { granted: true, record: held() },
        { granted: true, record: held(retained) },
        {
          granted: true,
          record: held({ phase: "dispatch_intent", result: completed }),
        },
        { granted: false, record: held({ phase: "delivery_acknowledged" }) },
      ],
    ],
    retain: [
      (b: OperationLedgerBridge) => b.retain(null, id, sent, false),
      held(retained),
      [
        held(),
        held({ phase: "dispatch_intent" }),
        held({ phase: "result_retained" }),
        held({
          ...retained,
          result: { ...completed, state: "outcome_unknown" },
        }),
      ],
    ],
    acknowledge: [
      each.acknowledge,
      held({ ...retained, phase: "delivery_acknowledged" }),
      [held(), held(retained)],
    ],
    discard: [
      (b: OperationLedgerBridge) => b.discard(null, id),
      held({ phase: "delivery_acknowledged" }),
      [held(), held({ phase: "dispatch_intent" })],
    ],
  } as const;

  it.each(Object.entries(ends))(
    "takes a %s answer in another phase as unknown",
    async (_name, [call, right, wrong]) => {
      expect(await call(core(ok(right)).bridge)).toMatchObject({
        status: "done",
      });
      for (const answer of wrong)
        expect(await call(core(ok(answer)).bridge)).toEqual({
          status: "unknown",
          code: failed,
        });
    },
  );

  it("sends nothing without a core or with a value no record holds", async () => {
    const c = core(ok(held()));
    expect(await c.bridge.prepare("short", id, "readonly")).toEqual({
      status: "refused",
      code: failed,
    });
    c.lose();
    expect(await c.bridge.prepare(null, id, "readonly")).toEqual({
      status: "refused",
      code: failed,
    });
    expect(c.calls).toEqual([]);
  });

  it("offers a call a full pipe did not take again, for a while", async () => {
    vi.useFakeTimers();
    try {
      const passing = core(new RequestNotSentError(), ok(held()));
      const first = passing.bridge.prepare(null, id, "readonly");
      await vi.advanceTimersByTimeAsync(20);
      expect(await first).toMatchObject({ status: "done" });
      const full = core(new RequestNotSentError());
      const second = full.bridge.intent(null, id);
      await vi.advanceTimersByTimeAsync(2_100);
      expect(await second).toEqual({ status: "refused", code: failed });
    } finally {
      vi.useRealTimers();
    }
  });
});
