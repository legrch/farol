import { EventEmitter } from "node:events";
import { PassThrough } from "node:stream";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Client } from "./client.ts";
import { Listeners } from "./listeners.ts";
import { Decoder, frame } from "./frame.ts";
import type { Json, Request } from "./wire.ts";

// A client over a framed in-memory peer that answers the handshake alone. It
// proves the client's rules, not what Go does.
function scripted() {
  const child = Object.assign(new EventEmitter(), {
    pid: 123,
    exitCode: null,
    signalCode: null,
    stdin: new PassThrough(),
    stdout: new PassThrough(),
    stderr: new PassThrough(),
    kill: vi.fn(() => true),
  });
  const context = { profileId: "profile", backendGeneration: "backend" };
  const sent: Request[] = [];
  const reply = (
    request: Request,
    data: Json = {},
    refusal?: Readonly<{ status: "unavailable"; code: string }>,
  ) => {
    const { operationId } = request.params;
    child.stdout.write(
      frame({
        jsonrpc: "2.0",
        id: request.id,
        result: {
          ...(refusal ?? { status: "ok", data }),
          requestId: request.id,
          context,
          ...(operationId === undefined ? {} : { operationId }),
        },
      }),
    );
  };
  const decoder = new Decoder();
  child.stdin.on("data", (bytes: Buffer) =>
    decoder.push(bytes, (value) => {
      const request = value as Request;
      if (request.method !== "core.handshake") sent.push(request);
      else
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
  const client = new Client(
    child as unknown as ChildProcessWithoutNullStreams,
    true,
  );
  const connect = () =>
    client.handshake(
      {
        protocolMajor: 1,
        protocolMinor: 0,
        buildId: "build",
        profileId: "profile",
      },
      1000,
    );
  const asked = (method: string) =>
    sent.filter((request) => request.method === method);
  return { child, client, connect, sent, reply, asked };
}
async function connected() {
  const f = scripted();
  await f.connect();
  return f;
}
const failure = (work: Promise<unknown>) =>
  work.then(
    () => undefined,
    (error: unknown) => error,
  );

afterEach(() => {
  vi.restoreAllMocks();
  vi.clearAllMocks();
  vi.useRealTimers();
});

describe("the loss of the backend", () => {
  it("is told in the tick it is noticed, long before the end of the child", async () => {
    const f = await connected();
    const order: string[] = [];
    f.client.onLost(() => {
      order.push("lost");
      throw new Error("LISTENER");
    });
    f.client.onLost(() => order.push("lost too"));
    f.client.onEnded(() => order.push("ended"));
    const waited = f.client
      .request("core.status", {})
      .catch(() => order.push("rejected"));
    f.child.stdout.emit("end");
    expect(order).toEqual(["lost", "lost too"]);
    await waited;
    expect(order).toEqual(["lost", "lost too", "rejected"]);
    // A later listener hears of it at once, and none hears of it twice.
    f.client.onLost(() => order.push("late"));
    f.child.emit("close", 1, null);
    await vi.waitFor(() => expect(order.at(-1)).toBe("ended"));
    expect(order).toEqual(["lost", "lost too", "rejected", "late", "ended"]);
  });

  it("is not a close that was asked for, nor told after its removal", async () => {
    const closed = await connected();
    const told = vi.fn();
    closed.client.onLost(told);
    const closing = closed.client.close();
    closed.child.emit("close", 0, null);
    await closing;
    const lost = await connected();
    lost.client.onLost(told)();
    lost.child.stdout.emit("end");
    lost.child.emit("close", 1, null);
    expect(told).not.toHaveBeenCalled();
  });
});

describe("the end of the child", () => {
  it("tells a crash once with its exit", async () => {
    const f = await connected();
    const ended = vi.fn();
    f.client.onEnded(ended);
    f.child.emit("close", null, "SIGSEGV");
    await vi.waitFor(() => expect(ended).toHaveBeenCalledTimes(1));
    expect(ended).toHaveBeenCalledWith({
      phase: "active",
      terminal: { exitCode: null, signal: "SIGSEGV", forced: false },
    });
    await f.client.close();
    expect(ended).toHaveBeenCalledTimes(1);
  });

  it("says nothing after a timeout until the exit is seen", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const ended = vi.fn();
    f.client.onEnded(ended);
    const lost = failure(
      f.client.request(
        "core.fresh.close",
        {},
        { operationId: "effect", deadlineAtMillis: Date.now() + 2000 },
      ),
    );
    await vi.advanceTimersByTimeAsync(2000);
    expect(await lost).toMatchObject({ code: "response_timeout" });
    await vi.advanceTimersByTimeAsync(5000);
    expect(f.child.kill).toHaveBeenCalledExactlyOnceWith("SIGKILL");
    // A later close by Farol does not make this end one it asked for.
    const closing = f.client.close();
    expect(ended).not.toHaveBeenCalled();
    f.child.emit("close", null, "SIGKILL");
    await closing;
    await vi.advanceTimersByTimeAsync(10000);
    expect(ended).toHaveBeenCalledExactlyOnceWith({
      phase: "active",
      terminal: { exitCode: null, signal: "SIGKILL", forced: true },
    });
  });

  it("tells the end Farol asked for as closing", async () => {
    const f = await connected();
    const ended = vi.fn();
    f.client.onEnded(ended);
    f.child.stdin.once("finish", () => f.child.emit("close", 0, null));
    await f.client.close();
    await vi.waitFor(() =>
      expect(ended).toHaveBeenCalledExactlyOnceWith({
        phase: "closing",
        terminal: { exitCode: 0, signal: null, forced: false },
      }),
    );
  });

  it("claims no exit it did not see, and tells one that comes late", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const ended = vi.fn();
    const removed = vi.fn();
    f.client.onEnded(() => {
      throw new Error("a listener's own failure");
    });
    f.client.onEnded(ended);
    f.client.onEnded(removed)();
    // An exit code alone is no exit that was seen.
    Object.assign(f.child, { exitCode: 0 });
    f.child.stdout.write(Buffer.alloc(4));
    await vi.advanceTimersByTimeAsync(5999);
    expect(ended).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(ended.mock.calls).toEqual([
      [{ phase: "active", terminal: "unobserved" }],
    ]);
    f.child.emit("close", 0, null);
    await vi.advanceTimersByTimeAsync(10000);
    const seen = {
      phase: "active",
      terminal: { exitCode: 0, signal: null, forced: false },
    };
    expect(ended.mock.calls.slice(1)).toEqual([[seen]]);
    expect(removed).not.toHaveBeenCalled();
    const after = vi.fn();
    f.client.onEnded(after);
    expect(after).toHaveBeenCalledExactlyOnceWith(seen);
  });

  it("tells an exit that came after the cleanup gave up", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const told: unknown[] = [];
    f.client.onEnded(({ terminal }) => told.push(terminal));
    f.child.stdout.write(Buffer.alloc(4));
    await vi.advanceTimersByTimeAsync(6000);
    expect(told).toEqual(["unobserved"]);
    f.child.emit("close", null, "SIGKILL");
    await vi.advanceTimersByTimeAsync(0);
    expect(told.slice(1)).toEqual([
      { exitCode: null, signal: "SIGKILL", forced: true },
    ]);
    await expect(f.client.close()).rejects.toMatchObject({
      code: "backend_cleanup_unconfirmed",
    });
  });
});

describe("a listener that comes or goes while others are told", () => {
  const end = { phase: "active", terminal: "unobserved" } as const;

  it("hears a loss and an end once when it is added from inside one", () => {
    const listeners = new Listeners();
    const lost = vi.fn();
    const ended = vi.fn();
    listeners.onLost(() => void listeners.onLost(lost));
    listeners.onEnded(() => void listeners.onEnded(ended));
    listeners.tellLost();
    listeners.tellEnded(end);
    expect(lost).toHaveBeenCalledTimes(1);
    expect(ended).toHaveBeenCalledTimes(1);
    expect(ended).toHaveBeenCalledWith(end);
  });

  it("hears once when an earlier one takes it off and adds it again", () => {
    const listeners = new Listeners();
    const lost = vi.fn();
    const ended = vi.fn();
    let offLost = () => {};
    let offEnded = () => {};
    listeners.onLost(() => {
      offLost();
      listeners.onLost(lost);
    });
    listeners.onEnded(() => {
      offEnded();
      listeners.onEnded(ended);
    });
    offLost = listeners.onLost(lost);
    offEnded = listeners.onEnded(ended);
    listeners.tellLost();
    listeners.tellEnded(end);
    expect(lost).toHaveBeenCalledTimes(1);
    expect(ended).toHaveBeenCalledTimes(1);
  });

  it("is told no more once an earlier one took it off", () => {
    const listeners = new Listeners();
    const lost = vi.fn();
    const ended = vi.fn();
    let offLost = () => {};
    let offEnded = () => {};
    listeners.onLost(() => offLost());
    listeners.onEnded(() => offEnded());
    offLost = listeners.onLost(lost);
    offEnded = listeners.onEnded(ended);
    listeners.tellLost();
    listeners.tellEnded(end);
    expect(lost).not.toHaveBeenCalled();
    expect(ended).not.toHaveBeenCalled();
  });
});
