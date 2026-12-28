import { EventEmitter } from "node:events";
import { PassThrough } from "node:stream";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { afterEach, describe, expect, it, vi } from "vitest";
import { behindSaveMillis } from "./call.ts";
import { Client } from "./client.ts";
import { Decoder, frame } from "./frame.ts";
import { ReadExpiredError } from "./errors.ts";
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

afterEach(() => {
  vi.restoreAllMocks();
  vi.clearAllMocks();
  vi.useRealTimers();
});

describe("the question after a call that expired", () => {
  const read = "task.registry.read";
  it("lets an effect share the question that a lost read asked", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const slow = f.client.request(
      "task.registry.edit",
      {},
      { operationId: "effect", timeoutMs: 8000 },
    );
    const expired = failure(f.client.request(read, {}));
    await vi.advanceTimersByTimeAsync(behindSaveMillis);
    await expired;
    await vi.advanceTimersByTimeAsync(23_000 - behindSaveMillis);
    for (const request of [...f.sent]) f.reply(request);
    await expect(slow).resolves.toMatchObject({ status: "ok" });
    await vi.advanceTimersByTimeAsync(2 * behindSaveMillis);
    expect(f.asked("core.status")).toHaveLength(1);
    expect(f.client.verifiedContext.backendGeneration).toBe("backend");
  });

  it("ends the client when the question is not answered either", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const received = vi.fn();
    const expired = failure(f.client.request(read, {}, { late: received }));
    // With a receiver the caller's own limit holds, here the ordinary 2 s.
    await vi.advanceTimersByTimeAsync(2000);
    expect(await expired).toBeInstanceOf(ReadExpiredError);
    await vi.advanceTimersByTimeAsync(behindSaveMillis - 1);
    expect(f.client.verifiedContext).toBeDefined();
    await vi.advanceTimersByTimeAsync(2);
    expect(() => f.client.verifiedContext).toThrow("backend_unavailable");
    expect(f.client.lifecycleObservations).toMatchObject([
      { event: "failure", phase: "active", code: "response_timeout" },
    ]);
    expect(f.asked("core.status")).toHaveLength(1);
    expect(received).not.toHaveBeenCalled();
  });

  it("leaves the end to an effect that may still hold the engine", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const finish = () =>
      f.client.request(
        "chat.task.finish",
        {},
        { operationId: "effect", timeoutMs: 24_000 },
      );
    const observe = () =>
      failure(
        f.client.request(
          "computer.tunnel.observe",
          {},
          { timeoutMs: 10_000, late: () => {} },
        ),
      );
    const slow = finish();
    const expired = observe();
    await vi.advanceTimersByTimeAsync(10_000);
    expect(await expired).toBeInstanceOf(ReadExpiredError);
    await vi.advanceTimersByTimeAsync(19_000);
    f.reply(f.asked("chat.task.finish")[0]!);
    await expect(slow).resolves.toMatchObject({ status: "ok" });
    // The next question is one of its own, and an effect that is still open after
    // it asks another at its own time.
    const lost = failure(finish());
    void observe();
    await vi.advanceTimersByTimeAsync(29_999);
    expect(f.asked("core.status")).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(behindSaveMillis);
    expect(f.asked("core.status")).toHaveLength(3);
    expect(f.client.verifiedContext).toBeDefined();
    await vi.advanceTimersByTimeAsync(2);
    expect(await lost).toMatchObject({ code: "response_timeout" });
    expect(() => f.client.verifiedContext).toThrow("backend_unavailable");
  });

  it.each([
    ["within its own time", 29_000, 1],
    ["after it", 35_000, 2],
  ])(
    "knows the late answer of a question that an effect outlasted, answered %s",
    async (_name, answeredAtMillis, questions) => {
      vi.useFakeTimers();
      const f = await connected();
      const slow = f.client.request(
        "chat.task.finish",
        {},
        { operationId: "effect", timeoutMs: 24_000 },
      );
      const expired = failure(
        f.client.request(
          "computer.tunnel.observe",
          {},
          { timeoutMs: 10_000, late: () => {} },
        ),
      );
      await vi.advanceTimersByTimeAsync(answeredAtMillis);
      expect(await expired).toBeInstanceOf(ReadExpiredError);
      expect(f.asked("core.status")).toHaveLength(questions);
      for (const request of [...f.sent]) f.reply(request);
      await expect(slow).resolves.toMatchObject({ status: "ok" });
      await vi.advanceTimersByTimeAsync(2 * behindSaveMillis);
      expect(f.client.verifiedContext.backendGeneration).toBe("backend");
      expect(f.client.lifecycleObservations).toEqual([]);
    },
  );

  it.each(["everything is answered", "a question is", "nothing is"])(
    "gives an effect its own time after a question that was out already, and %s",
    async (what) => {
      vi.useFakeTimers();
      const f = await connected();
      const edit = f.client.request(
        "task.registry.edit",
        {},
        { operationId: "effect", timeoutMs: 8000 },
      );
      const outcome = failure(edit);
      void failure(
        f.client.request(
          "computer.tunnel.observe",
          {},
          { timeoutMs: 10_000, late: () => {} },
        ),
      );
      // Asked at 10 s and given up at 25, where the edit has waited two of its
      // fifteen seconds: another question goes out for it.
      await vi.advanceTimersByTimeAsync(30_000);
      expect(f.asked("core.status")).toHaveLength(2);
      if (what === "everything is answered") {
        for (const request of [...f.sent]) f.reply(request);
        await expect(edit).resolves.toMatchObject({ status: "ok" });
        await vi.advanceTimersByTimeAsync(2 * behindSaveMillis);
        expect(f.client.verifiedContext.backendGeneration).toBe("backend");
        return;
      }
      if (what === "a question is") f.reply(f.asked("core.status")[1]!);
      else {
        await vi.advanceTimersByTimeAsync(7_999);
        expect(f.client.verifiedContext).toBeDefined();
      }
      await vi.advanceTimersByTimeAsync(2);
      expect(await outcome).toMatchObject({ code: "response_timeout" });
      expect(() => f.client.verifiedContext).toThrow("backend_unavailable");
    },
  );

  it("takes an answer to the question that a stall of this process held up", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const expired = failure(f.client.request(read, {}));
    await vi.advanceTimersByTimeAsync(behindSaveMillis);
    await expired;
    vi.advanceTimersByTime(behindSaveMillis);
    f.reply(f.asked("core.status")[0]!);
    await vi.advanceTimersByTimeAsync(1);
    expect(f.client.verifiedContext.backendGeneration).toBe("backend");
  });

  it("asks after a lost effect too, if its caller takes a late answer", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const received = vi.fn();
    const expired = failure(
      f.client.request(
        "core.fresh.close",
        {},
        { id: "mine", operationId: "effect", late: received },
      ),
    );
    await vi.advanceTimersByTimeAsync(2000);
    expect(await expired).toBeInstanceOf(ReadExpiredError);
    expect(f.asked("core.status")).toHaveLength(1);
    f.reply(f.asked("core.fresh.close")[0]!);
    await vi.advanceTimersByTimeAsync(behindSaveMillis - 1);
    expect(received).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ requestId: "mine", operationId: "effect" }),
    );
    expect(f.client.verifiedContext).toBeDefined();
    await vi.advanceTimersByTimeAsync(2);
    expect(() => f.client.verifiedContext).toThrow("backend_unavailable");
  });

  it("is asked after even while the pipe takes nothing else", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const write = f.child.stdin.write.bind(f.child.stdin);
    vi.spyOn(f.child.stdin, "write").mockImplementation(((bytes: Buffer) => {
      write(bytes);
      return false;
    }) as typeof write);
    const expired = failure(f.client.request(read, {}));
    await expect(f.client.request(read, {})).rejects.toMatchObject({
      code: "backpressure",
    });
    await vi.advanceTimersByTimeAsync(behindSaveMillis);
    await expired;
    expect(f.asked("core.status")).toHaveLength(1);
  });
});
