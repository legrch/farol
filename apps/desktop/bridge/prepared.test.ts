import { describe, expect, it } from "vitest";
import { BridgeError, type Client } from "./client.ts";
import { PreparedTaskBridge } from "./prepared.ts";
import type { ChatTaskFinish, Json, Outcome } from "./wire.ts";

// The client over a scripted core. The real Go owner answers these methods in
// modules/chat/desktop/task.

const context = { profileId: "profile", backendGeneration: "1" };
const operationId = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90";
const facts = { buildId: "build" };
const ok = (data: unknown): Partial<Outcome> => ({ data: data as Json });

function core(reply: Partial<Outcome> | Error) {
  const calls: { method: string; body: Json; effect: boolean }[] = [];
  const client: Pick<Client, "request" | "verifiedContext"> = {
    verifiedContext: context,
    async request(method, body, options = {}) {
      calls.push({ method, body, effect: options.operationId !== undefined });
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
  return { calls, bridge: new PreparedTaskBridge(client) };
}

const file = {
  name: "a.txt",
  mimeType: "text/plain",
  bytes: "7",
  sha256: "a".repeat(64),
  stagedPath: "/staging/a.txt",
};
const permit = { granted: true, send: { prompt: "message", files: [file] } };
const command: ChatTaskFinish = {
  operationId,
  state: "completed",
  deltaCount: "3",
  observedCharacters: "42",
  page: { routed: true, address: "https://chatgpt.com/c/1" },
};
// The record as the wire spells it, and as the desktop reads it.
const record = {
  operationId,
  kind: "attachment",
  phase: "result_retained",
  createdAt: "2026-12-23T00:00:00.000Z",
  updatedAt: "2026-12-23T00:00:01.000Z",
  result: {
    state: "completed",
    deltaCount: "3",
    observedCharacters: "42",
    attachmentCount: "1",
    totalBytes: "7",
    stagingCleanup: "removed",
  },
};
const saved = { view: "retained", continuity: "retained" };
const finished = { removed: true, saved, record };

const methods = [
  ["recover", true, {}, (b: PreparedTaskBridge) => b.recover()],
  [
    "current",
    false,
    { stands: true, confirmable: false, drop: false },
    (b: PreparedTaskBridge) => b.current({ kind: "attachment", facts }),
  ],
  [
    "prepare",
    true,
    { expiresAt: "2026-12-23T00:10:00.000Z", files: [] },
    (b: PreparedTaskBridge) =>
      b.prepare({
        operationId,
        kind: "attachment",
        facts,
        paths: [{ path: "/a" }],
      }),
  ],
  [
    "submit",
    true,
    permit,
    (b: PreparedTaskBridge) => b.submit({ operationId, facts, saved: true }),
  ],
  [
    "cancel",
    true,
    { removed: true },
    (b: PreparedTaskBridge) => b.cancel(operationId, true),
  ],
] as const;

describe("the prepared task bridge", () => {
  it.each(methods)(
    "sends %s once and answers done",
    async (name, effect, data, call) => {
      const c = core(ok(data));
      expect(await call(c.bridge)).toEqual({ status: "done", value: data });
      expect(c.calls).toMatchObject([{ method: `chat.task.${name}`, effect }]);
    },
  );

  it.each(methods)(
    "never repeats a %s that was not answered",
    async (_name, _effect, _data, call) => {
      const c = core(new BridgeError("unavailable", "backend_unavailable"));
      expect((await call(c.bridge)).status).not.toBe("done");
      expect(c.calls).toHaveLength(1);
    },
  );

  // A wire word ends at 256 bytes; a path does not.
  it("sends a long multibyte path", async () => {
    const c = core(ok({ expiresAt: "2026-12-23T00:10:00.000Z", files: [] }));
    const paths = [{ path: `/${"\u0416".repeat(200)}/note.txt` }];
    expect(
      await c.bridge.prepare({
        operationId,
        kind: "attachment",
        facts,
        paths,
      }),
    ).toMatchObject({ status: "done" });
    expect(c.calls[0]!.body).toMatchObject({ paths });
  });

  // A verdict that says both, or a denial that says nothing, is no verdict.
  it.each([
    ["granted with a drop", { ...permit, dropped: { removed: true } }],
    ["granted with a reason", { ...permit, code: "X" }],
    ["granted without a message", { granted: true }],
    ["denied with a message", { ...permit, granted: false, code: "X" }],
    ["denied without a reason", { granted: false }],
    [
      "dropped without a reason",
      { granted: false, dropped: { removed: true } },
    ],
  ])("takes a submit %s as unanswered", async (_name, data) => {
    const c = core(ok(data));
    expect(await c.bridge.submit({ operationId, facts, saved: true })).toEqual({
      status: "unknown",
      code: "CHATGPT_TASK_JOURNAL_FAILED",
    });
    expect(c.calls).toHaveLength(1);
  });

  it.each([
    { granted: false, code: "SETTINGS_UNAVAILABLE" },
    { granted: false, code: "X", dropped: { removed: false } },
  ])("takes the denial %o as answered", async (data) => {
    expect(
      await core(ok(data)).bridge.submit({ operationId, facts, saved: false }),
    ).toEqual({ status: "done", value: data });
  });

  it("reads what a finished task left, part by part", async () => {
    const c = core(ok(finished));
    expect(await c.bridge.finish(command)).toMatchObject({
      status: "done",
      value: {
        removed: true,
        saved: { status: "done", value: saved },
        record: {
          status: "done",
          value: {
            operationId,
            phase: "result_retained",
            result: { state: "completed", code: null, totalBytes: 7 },
          },
        },
      },
    });
    expect(c.calls).toEqual([
      { method: "chat.task.finish", body: command, effect: true },
    ]);
  });

  const { page: _page, ...pageless } = command;
  const lost = { status: "unknown", code: "CHATGPT_TASK_JOURNAL_FAILED" };
  const unsaved = {
    status: "unknown",
    code: "CHATGPT_CONVERSATION_STATE_FAILED",
  };
  // Neither, or both, or another task's: nothing is proven of that part.
  it.each([
    [
      "a refused conversation",
      command,
      { removed: true, savedFailure: "refused", record },
      { saved: { ...unsaved, status: "refused" }, record: { status: "done" } },
    ],
    [
      "a result that was not kept",
      command,
      { removed: false, saved, recordFailure: "unknown" },
      { removed: false, saved: { status: "done" }, record: lost },
    ],
    ["no part", command, { removed: true }, { saved: unsaved, record: lost }],
    [
      "a kept and failed part",
      command,
      { ...finished, savedFailure: "refused", recordFailure: "refused" },
      { saved: unsaved, record: lost },
    ],
    [
      "a conversation that contradicts itself",
      command,
      { ...finished, saved: { ...saved, continuity: "not_observed" } },
      { saved: unsaved, record: { status: "done" } },
    ],
    [
      "another operation's record",
      command,
      {
        ...finished,
        record: {
          ...record,
          operationId: "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a",
        },
      },
      { saved: { status: "done" }, record: lost },
    ],
    [
      "a record that ended otherwise",
      { ...command, state: "outcome_unknown" },
      finished,
      { record: lost },
    ],
    [
      "a record without its result",
      command,
      { ...finished, record: { ...record, phase: "dispatch_intent" } },
      { record: lost },
    ],
    [
      "a conversation that was left as it is",
      pageless,
      { removed: true, record },
      { saved: null, record: { status: "done" } },
    ],
  ] as const)("reads %s", async (_name, sent, data, value) => {
    expect(
      await core(ok(data)).bridge.finish(sent as ChatTaskFinish),
    ).toMatchObject({ status: "done", value });
  });

  it("takes a conversation nobody gave it to keep as unanswered", async () => {
    expect(await core(ok(finished)).bridge.finish(pageless)).toEqual(lost);
  });

  // A timeout ends the whole client, and the question waits its turn behind a
  // command that writes, which has eight seconds of its own.
  it("gives the question longer than a command in front of it", async () => {
    const limits: (number | undefined)[] = [];
    const bridge = new PreparedTaskBridge({
      verifiedContext: context,
      async request(_method, _body, options = {}) {
        limits.push(options.timeoutMs);
        throw new BridgeError("unavailable", "backend_unavailable");
      },
    });
    await bridge.current({ kind: "attachment", facts });
    await bridge.cancel(operationId, true);
    // It keeps three things one after another.
    await bridge.finish(command);
    expect(limits).toEqual([15_000, 8_000, 24_000]);
  });

  it("sends the preview that was left to the next start as such", async () => {
    const c = core(ok({ removed: true }));
    await c.bridge.cancel(operationId, true);
    expect(c.calls[0]!.body).toEqual({ operationId, keepRecord: true });
  });
});
