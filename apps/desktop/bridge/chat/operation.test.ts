import { describe, expect, it, vi } from "vitest";
import type { Client } from "../client.ts";
import { BridgeError, RequestNotSentError } from "../errors.ts";
import { OperationLedgerBridge } from "./operation.ts";
import type { Json, Outcome } from "../wire.ts";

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
  it("reports an unknown observation beside successful recovery", async () => {
    const c = core(ok({ records: [], observationUnknown: true }));
    expect(await c.bridge.recover(false, "persist:farol-dev-chatgpt")).toEqual({
      status: "done",
      value: [],
      observationUnknown: true,
    });
    expect(c.calls[0]?.body).toEqual({
      deep: false,
      fresh: false,
      partition: "persist:farol-dev-chatgpt",
    });
  });
  it("answers done with the record in the file's shape", async () => {
    const result = {
      state: "outcome_unknown",
      code: "CHATGPT_TASK_TIMEOUT",
      deltaCount: "2",
      observedCharacters: "9007199254740991",
      attachmentCount: "0",
      totalBytes: "0",
    };
    const c = core(ok({ record: held({ phase: "result_retained", result }) }));
    expect(await c.bridge.read()).toEqual({
      status: "done",
      value: {
        ...held({ phase: "result_retained" }),
        schema: 1,
        result: {
          state: "outcome_unknown",
          code: "CHATGPT_TASK_TIMEOUT",
          deltaCount: 2,
          observedCharacters: 9007199254740991,
          attachmentCount: 0,
          totalBytes: 0,
          stagingCleanup: null,
        },
      },
    });
  });

  it("reads without an operation identity", async () => {
    const c = core(ok({}), ok({ record: held() }));
    expect(await c.bridge.read()).toEqual({ status: "done", value: null });
    expect(await c.bridge.read()).toMatchObject({ status: "done" });
    expect(c.calls.map((call) => [call.body, call.effect])).toEqual([
      [{}, false],
      [{}, false],
    ]);
  });

  const each = {
    acknowledge: (b: OperationLedgerBridge) => b.acknowledge(id),
    recover: (b: OperationLedgerBridge) => b.recover(false),
    read: (b: OperationLedgerBridge) => b.read(),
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

  it("takes a record that was not asked for as unproven", async () => {
    for (const record of [
      held({ operationId: other }),
      held({ createdAt: "yesterday" }),
      held({ kind: "attachment" }),
    ])
      expect(await core(ok(record)).bridge.acknowledge(id)).toEqual({
        status: "unknown",
        code: failed,
      });
  });

  it("takes an acknowledge answer in another phase as unknown", async () => {
    const retained = {
      phase: "result_retained",
      result: {
        state: "send_requested",
        deltaCount: "0",
        observedCharacters: "0",
        attachmentCount: "0",
        totalBytes: "0",
      },
    };
    const right = held({ ...retained, phase: "delivery_acknowledged" });
    expect(await each.acknowledge(core(ok(right)).bridge)).toMatchObject({
      status: "done",
    });
    for (const answer of [held(), held(retained)])
      expect(await each.acknowledge(core(ok(answer)).bridge)).toEqual({
        status: "unknown",
        code: failed,
      });
  });

  it("sends nothing without a core or with a value no record holds", async () => {
    const c = core(ok(held()));
    expect(await c.bridge.acknowledge("short")).toEqual({
      status: "refused",
      code: failed,
    });
    c.lose();
    expect(await c.bridge.acknowledge(id)).toEqual({
      status: "refused",
      code: failed,
    });
    expect(c.calls).toEqual([]);
  });

  it("offers a call a full pipe did not take again, for a while", async () => {
    vi.useFakeTimers();
    try {
      const passing = core(new RequestNotSentError(), ok({}));
      const first = passing.bridge.read();
      await vi.advanceTimersByTimeAsync(20);
      expect(await first).toMatchObject({ status: "done" });
      const full = core(new RequestNotSentError());
      const second = full.bridge.acknowledge(id);
      await vi.advanceTimersByTimeAsync(2_100);
      expect(await second).toEqual({ status: "refused", code: failed });
    } finally {
      vi.useRealTimers();
    }
  });
});
