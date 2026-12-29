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
    expect(
      await c.bridge.recover(false, false, "persist:farol-dev-chatgpt"),
    ).toEqual({ status: "done", value: [], observationUnknown: true });
    expect(c.calls[0]?.body).toEqual({
      deep: false,
      fresh: false,
      partition: "persist:farol-dev-chatgpt",
    });
  });
  it("answers done with the record in the file's shape", async () => {
    const page = {
      phase: "submitted",
      event: "CHATGPT_TASK_TIMEOUT",
      notDispatched: false,
      deltaCount: "2",
      observedCharacters: "9007199254740991",
    };
    const result = {
      state: "outcome_unknown",
      code: "CHATGPT_TASK_TIMEOUT",
      deltaCount: page.deltaCount,
      observedCharacters: page.observedCharacters,
      attachmentCount: "0",
      totalBytes: "0",
    };
    const c = core(ok({ record: held({ phase: "result_retained", result }) }));
    expect(
      await c.bridge.finish(id, {
        phase: "submitted",
        event: "CHATGPT_TASK_TIMEOUT",
        notDispatched: false,
        deltaCount: 2,
        observedCharacters: 9007199254740991,
      }),
    ).toEqual({
      status: "done",
      value: {
        record: {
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
      },
    });
    expect(c.calls).toEqual([
      {
        method: "chat.check.finish",
        body: { operationId: id, ...page, intentRefused: false },
        effect: true,
      },
    ]);
  });

  it("begins a check, and permits only what Go granted", async () => {
    const begun = { prompt: "message", appName: "Farol" };
    const c = core(ok(begun), ok({ granted: false }));
    expect(
      await c.bridge.begin(id, "deep", { appName: "Farol", unread: false }),
    ).toEqual({
      status: "done",
      value: begun,
    });
    expect(await c.bridge.intent(id)).toEqual({
      status: "done",
      value: { granted: false },
    });
    expect(c.calls).toEqual([
      {
        method: "chat.check.begin",
        body: {
          operationId: id,
          test: "deep",
          unread: false,
          appName: "Farol",
        },
        effect: true,
      },
      {
        method: "chat.check.intent",
        body: { operationId: id },
        effect: true,
      },
    ]);
  });

  it("names no app where the window shows none, and needs Go's", async () => {
    const c = core(
      ok({ prompt: "message", appName: "Farol" }),
      ok({ prompt: "message" }),
    );
    expect(
      await c.bridge.begin(id, "deep", { appName: null, unread: false }),
    ).toMatchObject({
      status: "done",
      value: { appName: "Farol" },
    });
    expect(c.calls[0]!.body).toEqual({
      operationId: id,
      test: "deep",
      unread: false,
    });
    expect(
      await c.bridge.begin(id, "deep", { appName: null, unread: false }),
    ).toMatchObject({
      status: "unknown",
    });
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

  const sent = {
    phase: "submitted",
    event: "click",
    notDispatched: false,
    deltaCount: 0,
    observedCharacters: 0,
  } as const;
  const each = {
    begin: (b: OperationLedgerBridge) =>
      b.begin(id, "deep", { appName: "Farol", unread: false }),
    intent: (b: OperationLedgerBridge) => b.intent(id),
    finish: (b: OperationLedgerBridge) => b.finish(id, sent),
    acknowledge: (b: OperationLedgerBridge) => b.acknowledge(null, id),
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

  it("takes a record that was not asked for as unproven", async () => {
    for (const record of [
      held({ operationId: other }),
      held({ createdAt: "yesterday" }),
      held({ kind: "attachment" }),
    ])
      expect(await core(ok(record)).bridge.acknowledge(id, id)).toEqual({
        status: "unknown",
        code: failed,
      });
  });

  // Each command ends in one phase; a done answer in another proves nothing.
  const requested = {
    state: "send_requested",
    deltaCount: "0",
    observedCharacters: "0",
    attachmentCount: "0",
    totalBytes: "0",
  };
  const retained = { phase: "result_retained", result: requested };

  it("rejects inconsistent manual check replies without replacing the result", async () => {
    const waiting = {
      ...sent,
      phase: "awaiting_acknowledgement",
      event: "throw",
    } as const;
    const refusal = {
      ...requested,
      state: "failed_before_submit",
      code: "CHATGPT_SUBMIT_UNAVAILABLE",
    };
    const unknown = {
      ...requested,
      state: "outcome_unknown",
      code: "CHATGPT_TASK_ERROR",
    };
    const cause = "CONNECTOR_APP_VERIFICATION_STATE_CHANGED";
    const reply = (
      result: typeof requested & { code?: string },
      reason?: string,
    ) =>
      core(
        ok({
          record: held({ ...retained, result }),
          ...(reason && { cause: reason }),
        }),
      ).bridge;
    for (const [page, result, reason] of [
      [waiting, { ...requested, state: "completed" }],
      [sent, unknown],
      [sent, requested, cause],
      [waiting, requested],
      [{ ...waiting, phase: "submitted" }, refusal],
      [waiting, refusal],
      [
        waiting,
        {
          ...refusal,
          state: "not_authenticated",
          code: "CHATGPT_SIGN_IN_REQUIRED",
        },
      ],
      [waiting, unknown, cause],
      [{ ...waiting, phase: "submitted", notDispatched: true }, refusal],
    ] as const) {
      expect(await reply(result, reason).finish(id, page)).toEqual({
        status: "unknown",
        code: failed,
      });
    }
    expect(
      await reply(refusal).finish(id, { ...waiting, notDispatched: true }),
    ).toMatchObject({ status: "done" });
    expect(
      await reply(refusal, cause).finish(id, {
        ...waiting,
        phase: "not_attempted",
        event: "session",
      }),
    ).toMatchObject({ status: "done", value: { cause } });
  });

  const ends = {
    finish: [
      each.finish,
      { record: held(retained) },
      [
        { record: held() },
        { record: held({ phase: "dispatch_intent" }) },
        { record: held({ phase: "result_retained" }) },
        {
          record: held({
            ...retained,
            result: { ...requested, deltaCount: "1" },
          }),
        },
        { record: held({ ...retained, operationId: other }) },
      ],
    ],
    acknowledge: [
      each.acknowledge,
      held({ ...retained, phase: "delivery_acknowledged" }),
      [held(), held(retained)],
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
    expect(
      await c.bridge.begin("short", "deep", {
        appName: "Farol",
        unread: false,
      }),
    ).toEqual({
      status: "refused",
      code: failed,
    });
    c.lose();
    expect(
      await c.bridge.begin(id, "deep", { appName: "Farol", unread: false }),
    ).toEqual({
      status: "refused",
      code: failed,
    });
    expect(c.calls).toEqual([]);
  });

  it("offers a call a full pipe did not take again, for a while", async () => {
    vi.useFakeTimers();
    try {
      const passing = core(
        new RequestNotSentError(),
        ok({ prompt: "message", appName: "Farol" }),
      );
      const first = passing.bridge.begin(id, "deep", {
        appName: "Farol",
        unread: false,
      });
      await vi.advanceTimersByTimeAsync(20);
      expect(await first).toMatchObject({ status: "done" });
      const full = core(new RequestNotSentError());
      const second = full.bridge.intent(id);
      await vi.advanceTimersByTimeAsync(2_100);
      expect(await second).toEqual({ status: "refused", code: failed });
    } finally {
      vi.useRealTimers();
    }
  });
});
