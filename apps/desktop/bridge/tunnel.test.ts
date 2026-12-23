import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { EventEmitter } from "node:events";
import { PassThrough } from "node:stream";
import { afterEach, describe, expect, it, vi } from "vitest";

import { BridgeError, Client, RequestNotSentError } from "./client.ts";
import { Decoder, frame } from "./frame.ts";
import { TunnelBridge } from "./tunnel.ts";
import type { Json, Outcome, Request } from "./wire.ts";

const context = { profileId: "p", backendGeneration: "g" };

type Reply = Error | Partial<Outcome>;

function bridge(...replies: Reply[]) {
  const sent: { method: string; operationId: string | undefined }[] = [];
  const pauses: number[] = [];
  const client = {
    verifiedContext: context,
    async request(
      method: string,
      _body: Json,
      options: { id?: string; operationId?: string } = {},
    ) {
      sent.push({ method, operationId: options.operationId });
      const reply = replies.shift() ?? { status: "ok", data: { job: "1" } };
      if (reply instanceof Error) throw reply;
      return {
        requestId: options.id!,
        context,
        ...(options.operationId ? { operationId: options.operationId } : {}),
        ...reply,
      } as Outcome;
    },
  } as unknown as Client;
  return {
    tunnel: new TunnelBridge(client, async (millis) => {
      pauses.push(millis);
    }),
    sent,
    pauses,
  };
}

describe("tunnel transport", () => {
  it("answers the job of a call that was taken", async () => {
    const h = bridge();
    expect(await h.tunnel.stop()).toEqual({ status: "done", job: "1" });
    expect(h.sent[0]!.operationId).toBeDefined();
  });

  it("names the job it withdraws, as an effect", async () => {
    const h = bridge();
    expect(await h.tunnel.withdraw({ job: "1" })).toEqual({
      status: "done",
      job: "1",
    });
    expect(h.sent[0]!.method).toBe("computer.tunnel.withdraw");
    expect(h.sent[0]!.operationId).toBeDefined();
  });

  it("asks before every try and sends nothing once admission is gone", async () => {
    const busy = { status: "refused", code: "handler_backpressure" } as const;
    const h = bridge(busy, busy);
    let asked = 0;
    expect(await h.tunnel.admit({ job: "1" }, () => ++asked < 2)).toEqual({
      status: "refused",
      code: "CONNECTOR_ADMISSION_WITHDRAWN",
    });
    expect(asked).toBe(2);
    expect(h.sent).toHaveLength(1);
  });

  it.each<[string, Reply]>([
    ["a server refusal", { status: "refused", code: "invalid_request" }],
    [
      "a call never written",
      new RequestNotSentError("request_deadline_expired"),
    ],
    ["a caller error", new BridgeError("refused", "oversized_request")],
    ["a core that never ran", new BridgeError("unavailable", "no_core")],
  ])("calls %s refused", async (_name, reply) => {
    expect((await bridge(reply).tunnel.stop()).status).toBe("refused");
  });

  it.each<[string, Reply]>([
    ["a lost answer", new BridgeError("unknown", "response_timeout")],
    ["an unclassified failure", new Error("broken")],
    ["an unknown answer", { status: "unknown", code: "lost" }],
    ["an answer without a job", { status: "ok", data: {} }],
    ["another call's answer", { requestId: "other", status: "ok" }],
  ])("calls %s unknown and asks once", async (_name, reply) => {
    const h = bridge(reply);
    expect((await h.tunnel.stop()).status).toBe("unknown");
    expect(h.sent).toHaveLength(1);
  });

  it("asks a call with no room again, as the same operation, then stops", async () => {
    const full = {
      status: "unavailable",
      code: "handler_backpressure",
    } as const;
    const h = bridge(full, full);
    expect((await h.tunnel.stop()).status).toBe("done");
    expect(h.pauses).toEqual([100, 200]);
    expect(new Set(h.sent.map((call) => call.operationId)).size).toBe(1);
    const busy = bridge(full, full, full, full, full, full);
    expect(await busy.tunnel.stop()).toEqual({
      status: "refused",
      code: "handler_backpressure",
    });
    expect(busy.sent).toHaveLength(5);
  });

  it("throws a failed read", async () => {
    const h = bridge({ status: "refused", code: "invalid_request" });
    await expect(h.tunnel.observe({ next: true })).rejects.toThrow(
      "invalid_request",
    );
  });
});

// The real framed client over in-memory pipes: the test answers when it likes,
// as a core does whose reader is held by a serial handler.
const clients: Client[] = [];
afterEach(async () => {
  vi.useRealTimers();
  for (const client of clients.splice(0)) await client.close();
});
async function piped() {
  const child = Object.assign(new EventEmitter(), {
    stdin: new PassThrough(),
    stdout: new PassThrough(),
    stderr: new PassThrough(),
    exitCode: 0,
    signalCode: null,
  });
  const requests: Request[] = [];
  const reply = (request: Request, data: unknown) =>
    child.stdout.write(
      frame({
        jsonrpc: "2.0",
        id: request.id,
        result: { status: "ok", requestId: request.id, context, data },
      }),
    );
  const decoder = new Decoder();
  child.stdin.on("data", (bytes: Buffer) =>
    decoder.push(bytes, (raw) => {
      const request = raw as Request;
      requests.push(request);
      if (request.method === "core.handshake")
        reply(request, {
          protocolMajor: 1,
          protocolMinor: 0,
          buildId: "build",
          ...context,
          capabilities: [],
          maxFrameBytes: 1048576,
        });
    }),
  );
  child.stdin.on("end", () => child.emit("close", 0, null));
  const client = new Client(child as unknown as ChildProcessWithoutNullStreams);
  clients.push(client);
  await client.handshake(
    {
      protocolMajor: 1,
      protocolMinor: 0,
      buildId: "build",
      profileId: "p",
    },
    1000,
  );
  vi.useFakeTimers();
  return { client, requests, reply, tunnel: new TunnelBridge(client) };
}

const seen = {
  state: { running: false, unresolved: false, stops: "0", revision: "1" },
};
const finished = { ...seen, done: { job: "7", status: "ok" } };

describe("the long read of the queue", () => {
  it("expires alone and still delivers a late answer with its job", async () => {
    const h = await piped();
    const late = vi.fn();
    const first = h.tunnel.observe({ next: true }, late);
    const expired = expect(first).rejects.toMatchObject({
      code: "tunnel_read_expired",
    });
    const held = h.requests.at(-1)!;
    await vi.advanceTimersByTimeAsync(10_000);
    await expired;
    // The core lives and takes the next read.
    const second = h.tunnel.observe({});
    h.reply(held, finished);
    h.reply(h.requests.at(-1)!, seen);
    expect(await second).toEqual(seen);
    expect(late).toHaveBeenCalledExactlyOnceWith(finished);
    expect(h.client.verifiedContext).toEqual(context);
  });

  it("bounds the reads it still awaits, and no other call", async () => {
    const h = await piped();
    const reads = Array.from({ length: 16 }, () =>
      h.tunnel.observe({ next: true }, () => {}).catch(() => undefined),
    );
    await vi.advanceTimersByTimeAsync(10_000);
    await Promise.all(reads);
    await expect(
      h.tunnel.observe({ next: true }, () => {}),
    ).rejects.toBeInstanceOf(RequestNotSentError);
    const sent = h.requests.length;
    void h.client.request("core.status", {}).catch(() => undefined);
    expect(h.requests.length).toBe(sent + 1);
    h.reply(h.requests.at(-1)!, { alive: true });
  });
});
