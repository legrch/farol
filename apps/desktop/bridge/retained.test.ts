import { describe, expect, it } from "vitest";
import { BridgeError, type Client, RequestNotSentError } from "./client.ts";
import { RetainedConversationBridge } from "./retained.ts";
import type { Json, Outcome } from "./wire.ts";

// The client over a scripted core. No process or file is involved.

const context = { profileId: "profile", backendGeneration: "1" };
const id = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90";
const address = "https://chatgpt.com/c/12345678-abcd";
const failed = "CHATGPT_CONVERSATION_STATE_FAILED";
const task = {
  operationId: id,
  outcome: "completed",
  routed: true,
  address,
} as const;
const kept = { view: "retained", continuity: "retained" } as const;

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
  return { calls, bridge: new RetainedConversationBridge(client) };
}

describe("the saved conversation bridge", () => {
  it("asks each method once and names no place for the record", async () => {
    const c = core({ data: kept });
    await c.bridge.recover(null);
    await c.bridge.recover("http://127.0.0.1:4173");
    expect(await c.bridge.retain(task)).toEqual({
      status: "done",
      value: kept,
    });
    await c.bridge.remove();
    expect(c.calls).toEqual([
      { method: "chat.conversation.recover", body: {}, effect: true },
      {
        method: "chat.conversation.recover",
        body: { fixtureOrigin: "http://127.0.0.1:4173" },
        effect: true,
      },
      { method: "chat.conversation.retain", body: task, effect: true },
      { method: "chat.conversation.remove", body: {}, effect: true },
    ]);
  });

  it.each([
    [{ status: "refused", code: failed } as const, "refused"],
    [{ status: "unknown", code: failed } as const, "unknown"],
    [new BridgeError("unknown", "request_timeout"), "unknown"],
    [new BridgeError("unavailable", "backend_unavailable"), "refused"],
    [new Error("anything"), "unknown"],
    // An answer that cannot be read may follow a write.
    [{ data: { view: "gone" } } satisfies Partial<Outcome>, "unknown"],
  ])("answers %o as %s", async (reply, status) => {
    const c = core(reply);
    expect((await c.bridge.retain(task)).status).toBe(status);
    expect(c.calls).toHaveLength(1);
  });

  const failure = { refusal: failed } as const;
  const review = {
    view: "review_required",
    continuity: "review_required",
    refusal: "CHATGPT_CONVERSATION_REVIEW_REQUIRED",
  } as const;
  const fresh = { view: "new", continuity: "not_observed" } as const;
  const lost = { view: "unavailable", continuity: "unavailable" } as const;
  const opened = { ...kept, address };

  it.each([
    ["recover", opened, "done"],
    ["recover", fresh, "done"],
    ["recover", review, "done"],
    ["recover", { ...lost, ...failure }, "done"],
    ["recover", kept, "unknown"],
    ["recover", { ...fresh, address }, "unknown"],
    ["recover", lost, "unknown"],
    ["recover", { ...review, refusal: undefined }, "unknown"],
    ["recover", { ...review, refusal: failed }, "unknown"],
    ["recover", { ...opened, ...failure }, "unknown"],
    ["recover", { ...opened, continuity: "not_observed" }, "unknown"],
    ["retain", kept, "done"],
    ["retain", review, "done"],
    ["retain", { ...kept, continuity: "unavailable" }, "done"],
    ["retain", opened, "unknown"],
    ["retain", { ...fresh, continuity: "retained" }, "unknown"],
    ["remove", fresh, "done"],
    ["remove", kept, "unknown"],
    ["remove", { ...fresh, ...failure }, "unknown"],
    ["remove", { ...fresh, address }, "unknown"],
    ["remove", { ...fresh, continuity: "unavailable" }, "unknown"],
    ["remove", { ...fresh, dismissed: task.operationId }, "done"],
    ["recover", { ...opened, dismissed: task.operationId }, "unknown"],
    ["retain", { ...kept, dismissed: task.operationId }, "unknown"],
  ] as const)(
    "takes an answer of %s, %o, as %s",
    async (call, data, status) => {
      const { bridge } = core({
        data: JSON.parse(JSON.stringify(data)) as Json,
      });
      const answer = await (call === "recover"
        ? bridge.recover(null)
        : call === "retain"
          ? bridge.retain(task)
          : bridge.remove());
      expect(answer.status).toBe(status);
    },
  );

  it("refuses a body the wire cannot carry, without sending it", async () => {
    const c = core({ data: kept });
    expect(
      await c.bridge.retain({ ...task, address: "a".repeat(8_193) }),
    ).toEqual({ status: "refused", code: failed });
    expect(c.calls).toEqual([]);
  });

  it("asks a pipe that took nothing again, and nothing else", async () => {
    let attempts = 0;
    const bridge = new RetainedConversationBridge({
      verifiedContext: context,
      async request(_method, _body, options = {}) {
        if (++attempts === 1) throw new RequestNotSentError();
        return {
          status: "ok",
          requestId: options.id!,
          operationId: options.operationId!,
          context,
          data: kept,
        };
      },
    });
    expect((await bridge.retain(task)).status).toBe("done");
    expect(attempts).toBe(2);
  });
});
