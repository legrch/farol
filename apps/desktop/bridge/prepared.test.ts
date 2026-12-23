import { describe, expect, it } from "vitest";
import { BridgeError, type Client } from "./client.ts";
import { PreparedTaskBridge } from "./prepared.ts";
import type { Json, Outcome } from "./wire.ts";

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
    { granted: true, drop: false },
    (b: PreparedTaskBridge) => b.submit({ operationId, facts }),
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

  it("sends the preview that was left to the next start as such", async () => {
    const c = core(ok({ removed: true }));
    await c.bridge.cancel(operationId, true);
    expect(c.calls[0]!.body).toEqual({ operationId, keepRecord: true });
  });
});
