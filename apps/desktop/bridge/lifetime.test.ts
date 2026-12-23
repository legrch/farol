import { describe, expect, it, vi } from "vitest";
import { BridgeError, RequestNotSentError, type Client } from "./client.ts";
import {
  LifetimeBridge,
  LifetimeFailure,
  LifetimeUnanswered,
} from "./lifetime.ts";
import type { Json, Outcome } from "./wire.ts";

const context = { profileId: "profile", backendGeneration: "backend" };
const revision = { lifecycleId: "life", stopRevision: "1" };
type Options = { id?: string; operationId?: string; timeoutMs?: number };

function answers(
  data: Json = {},
  change: Partial<Outcome> = {},
): Client["request"] {
  return (async (_method: string, _body: Json, options: Options = {}) => ({
    status: "ok",
    requestId: options.id,
    ...(options.operationId ? { operationId: options.operationId } : {}),
    context,
    data,
    ...change,
  })) as Client["request"];
}

function bridge(respond: Client["request"] = answers()) {
  const request = vi.fn(respond);
  return {
    request,
    bridge: new LifetimeBridge({ request, verifiedContext: context }),
  };
}

describe("the launch root bridge", () => {
  it("names each change with an operation and no read", async () => {
    const state = {
      ...revision,
      stopping: false,
      unconfirmed: false,
      interrupted: false,
    };
    const f = bridge((method, body, options) =>
      answers(
        method === "computer.launch.stop"
          ? revision
          : method === "computer.launch.observe"
            ? state
            : {},
      )(method, body, options),
    );
    // A revision read from a state carries only its two fields.
    await f.bridge.prepare("a".repeat(64), state);
    await expect(f.bridge.stop()).resolves.toEqual(revision);
    await f.bridge.wait();
    await f.bridge.confirm(revision);
    await f.bridge.observe();
    await f.bridge.drain();
    await f.bridge.release();
    await f.bridge.clearReceipt();
    expect(
      f.request.mock.calls.map(([method, body, options]) => [
        method,
        body,
        options?.operationId !== undefined,
      ]),
    ).toEqual([
      [
        "computer.launch.prepare",
        { digest: "a".repeat(64), ...revision },
        true,
      ],
      ["computer.launch.stop", {}, true],
      ["computer.launch.wait", {}, false],
      ["computer.launch.confirm", revision, true],
      ["computer.launch.observe", {}, false],
      ["computer.launch.drain", {}, true],
      ["computer.launch.release", {}, true],
      ["computer.receipt.clear", {}, true],
    ]);
    expect(f.request.mock.calls[0]?.[2]?.timeoutMs).toBe(15_000);
  });

  it("answers the proof of a cleanup", async () => {
    const proof = {
      parentOperationId: "parent",
      effectId: "effect",
      readback: "verified-absent",
      digest: "d".repeat(64),
    };
    await expect(
      bridge(answers(proof)).bridge.confirmReceipt("parent", "effect"),
    ).resolves.toEqual(proof);
    await expect(
      bridge().bridge.confirmReceipt("parent", "effect"),
    ).rejects.toBeInstanceOf(LifetimeUnanswered);
  });

  it.each(["refused", "unknown", "unavailable"] as const)(
    "throws the code of an answered %s call",
    async (status) => {
      const call = bridge(
        answers({}, { status, code: "COMPUTER_MCP_STOPPING" }),
      ).bridge.stop();
      await expect(call).rejects.toThrow("COMPUTER_MCP_STOPPING");
      await expect(call).rejects.toMatchObject({ answer: status });
      await expect(call).rejects.not.toBeInstanceOf(LifetimeUnanswered);
    },
  );

  it.each([
    ["a lost answer", new BridgeError("unknown", "response_timeout")],
    ["a closed channel", new Error("closed")],
  ])("cannot tell what %s did", async (_name, failure) => {
    await expect(
      bridge(async () => {
        throw failure;
      }).bridge.stop(),
    ).rejects.toBeInstanceOf(LifetimeUnanswered);
  });

  it.each([
    new RequestNotSentError("request_deadline_expired"),
    new BridgeError("refused", "duplicate_request_id"),
  ])("refuses a call that was never sent: $code", async (failure) => {
    const call = bridge(async () => {
      throw failure;
    }).bridge.stop();
    await expect(call).rejects.toThrow(failure.code);
    await expect(call).rejects.toMatchObject({ answer: "unsent" });
    await expect(call).rejects.not.toBeInstanceOf(LifetimeUnanswered);
  });

  it("takes a call the core had no room for as never sent", async () => {
    const call = bridge(
      answers({}, { status: "unavailable", code: "handler_backpressure" }),
    ).bridge.release();
    await expect(call).rejects.toBeInstanceOf(LifetimeFailure);
    await expect(call).rejects.toMatchObject({ answer: "unsent" });
  });

  it("takes an answer to another call for none", async () => {
    await expect(
      bridge(answers({}, { requestId: "other" })).bridge.stop(),
    ).rejects.toBeInstanceOf(LifetimeUnanswered);
  });

  it("writes nothing to a lost core", async () => {
    const request = vi.fn();
    const lost = new LifetimeBridge({
      request,
      get verifiedContext(): never {
        throw new BridgeError("unavailable", "backend_unavailable");
      },
    });
    await expect(lost.drain()).rejects.toBeInstanceOf(LifetimeUnanswered);
    expect(request).not.toHaveBeenCalled();
  });
});
