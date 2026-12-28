import { EventEmitter } from "node:events";
import { PassThrough } from "node:stream";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { afterEach, describe, expect, it, vi } from "vitest";
import { behindSaveMillis } from "./call.ts";
import { Client } from "./client.ts";
import { Decoder, frame } from "./frame.ts";
import { ReadExpiredError } from "./errors.ts";
import {
  answeredInOrder,
  methodKinds,
  type Json,
  type Request,
} from "./wire.ts";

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

describe("what a request goes through", () => {
  const read = "task.registry.read";
  const edit = "task.registry.edit";
  const health = "computer.connector.health";
  const binding = {
    buildId: "build",
    profileId: "profile",
    backendGeneration: "backend",
    runtimeId: "runtime",
    connectorGeneration: "1",
  };
  const healthBody = { binding, expectedInstanceId: "instance" };
  const healthy = {
    ...healthBody,
    state: "unobserved",
    reason: "missing_snapshot",
    localReady: false,
  };

  it("is awaited before it is written", async () => {
    const f = await connected();
    const write = f.child.stdin.write.bind(f.child.stdin);
    vi.spyOn(f.child.stdin, "write").mockImplementation(((bytes: Buffer) => {
      const taken = write(bytes);
      f.reply(f.sent.at(-1)!);
      return taken;
    }) as typeof write);
    await expect(
      f.client.request(edit, {}, { id: "mine", operationId: "effect" }),
    ).resolves.toMatchObject({ requestId: "mine", status: "ok" });
    expect(f.client.lifecycleObservations).toEqual([]);
  });

  it("is unknown and never written again when the pipe fails under it", async () => {
    const f = await connected();
    const write = vi.spyOn(f.child.stdin, "write").mockImplementation(() => {
      throw new Error("EPIPE");
    });
    const waited = failure(f.client.request(read, {}));
    expect(
      await failure(f.client.request(edit, {}, { operationId: "effect" })),
    ).toMatchObject({ state: "unavailable", code: "backend_unavailable" });
    expect(await waited).toMatchObject({
      state: "unknown",
      code: "transport_failed",
    });
    expect(write).toHaveBeenCalledTimes(1);
  });

  it("is refused while the pipe is full, and taken once it has drained", async () => {
    const f = await connected();
    const write = f.child.stdin.write.bind(f.child.stdin);
    const full = vi.spyOn(f.child.stdin, "write").mockImplementation(((
      bytes: Buffer,
    ) => {
      write(bytes);
      return false;
    }) as typeof write);
    const first = f.client.request(read, {});
    await expect(f.client.request(read, {})).rejects.toMatchObject({
      state: "unavailable",
      code: "backpressure",
    });
    full.mockRestore();
    f.child.stdin.emit("drain");
    const second = f.client.request(read, {});
    for (const request of [...f.sent]) f.reply(request);
    await Promise.all([first, second]);
    expect(f.sent.map((request) => request.id.split(":").at(-1))).toEqual([
      "2",
      "3",
    ]);
  });

  it("has 32 places, and the diagnostics have 32 of their own until each is answered", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const change = (index: number) =>
      f.client.request(edit, {}, { operationId: `effect-${index}` });
    const look = () => f.client.request(health, healthBody);
    const changes = Array.from({ length: 32 }, (_, index) => change(index));
    await expect(change(32)).rejects.toMatchObject({ code: "backpressure" });
    const looks = Array.from({ length: 32 }, () => failure(look()));
    await expect(look()).rejects.toMatchObject({ code: "backpressure" });
    for (const request of f.asked(edit)) f.reply(request);
    await Promise.all(changes);
    await vi.advanceTimersByTimeAsync(2000);
    for (const expired of await Promise.all(looks))
      expect(expired).toMatchObject({ code: "connector_health_expired" });
    // Expired, and still awaited: only an answer gives the place back.
    await expect(look()).rejects.toMatchObject({ code: "backpressure" });
    f.reply(f.asked(health)[0]!, healthy);
    const next = look();
    f.reply(f.asked(health).at(-1)!, healthy);
    await expect(next).resolves.toMatchObject({ status: "ok" });
    expect(f.client.lifecycleObservations).toEqual([]);
  });

  it("knows a late answer once", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const late = vi.fn(() => {
      throw new Error("the receiver's own failure");
    });
    const expired = failure(f.client.request(read, {}, { late }));
    await vi.advanceTimersByTimeAsync(2000);
    expect(await expired).toBeInstanceOf(ReadExpiredError);
    f.reply(f.asked(read)[0]!);
    expect(late).toHaveBeenCalledTimes(1);
    expect(f.client.verifiedContext).toBeDefined();
    f.reply(f.asked(read)[0]!);
    expect(late).toHaveBeenCalledTimes(1);
    expect(f.client.lifecycleObservations).toMatchObject([
      { event: "failure", code: "crossed_response_id" },
    ]);
  });

  it("is refused alone by a fault of the engine", async () => {
    const f = await connected();
    const refused = f.client.request(read, {});
    f.child.stdout.write(
      frame({
        jsonrpc: "2.0",
        id: f.sent[0]!.id,
        error: { code: -32600, message: "not_admitted" },
      }),
    );
    await expect(refused).rejects.toMatchObject({
      state: "refused",
      code: "not_admitted",
    });
    expect(f.client.verifiedContext.backendGeneration).toBe("backend");
  });
});

describe("a read that is not answered in time", () => {
  const read = "task.registry.read";
  it("ends alone, and its late answer changes nothing", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const expired = failure(f.client.request(read, {}));
    const second = failure(f.client.request(read, {}));
    await vi.advanceTimersByTimeAsync(behindSaveMillis);
    for (const lost of [await expired, await second])
      expect(lost).toMatchObject({
        state: "unknown",
        code: "response_timeout",
      });
    // One question for both.
    expect(f.asked("core.status")).toHaveLength(1);
    const next = f.client.request(read, {}, { id: "next" });
    for (const request of [...f.sent]) f.reply(request);
    await expect(next).resolves.toMatchObject({ requestId: "next" });
    await vi.advanceTimersByTimeAsync(2 * behindSaveMillis);
    expect(f.client.verifiedContext.backendGeneration).toBe("backend");
    expect(f.client.lifecycleObservations).toEqual([]);
    expect(f.asked(read)).toHaveLength(3);
    // The question was answered, so the next lost read asks anew.
    const later = failure(f.client.request(read, {}));
    await vi.advanceTimersByTimeAsync(behindSaveMillis);
    await later;
    expect(f.asked("core.status")).toHaveLength(2);
  });

  it("waits out a save whatever less was asked, but not a host deadline", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const patient = f.client.request(read, {}, { timeoutMs: 5000 });
    const bounded = failure(
      f.client.request(read, {}, { deadlineAtMillis: Date.now() + 5000 }),
    );
    await vi.advanceTimersByTimeAsync(5000);
    expect(await bounded).toMatchObject({ code: "response_timeout" });
    await vi.advanceTimersByTimeAsync(behindSaveMillis - 5001);
    f.reply(f.sent[0]!);
    await expect(patient).resolves.toMatchObject({ status: "ok" });
  });

  it.each([
    ["chat.operation.recover", 8000, 23000],
    ["task.registry.edit", 8000, 23000],
    ["computer.check.claim", 8000, 23000],
    ["task.registry.open", 20000, 30000],
  ])(
    "keeps %s and its client when Go answers it before the question",
    async (method, timeoutMs, limit) => {
      vi.useFakeTimers();
      const f = await connected();
      const slow = f.client.request(
        method,
        {},
        { id: "slow", operationId: "effect", timeoutMs },
      );
      await vi.advanceTimersByTimeAsync(limit - 1);
      expect(f.asked("core.status")).toHaveLength(0);
      await vi.advanceTimersByTimeAsync(behindSaveMillis);
      for (const request of [...f.sent]) f.reply(request);
      await expect(slow).resolves.toMatchObject({
        requestId: "slow",
        operationId: "effect",
        status: "ok",
      });
      await vi.advanceTimersByTimeAsync(2 * behindSaveMillis);
      expect(f.client.verifiedContext.backendGeneration).toBe("backend");
      expect(f.client.lifecycleObservations).toEqual([]);
      expect(f.sent.map((request) => request.method)).toEqual([
        method,
        "core.status",
      ]);
    },
  );

  it.each([
    ["the question is answered without it", true, 23_000],
    ["nothing is answered", false, 23_000 + behindSaveMillis + 1],
  ])(
    "loses an effect for good when %s",
    async (_name, answered, lostAtMillis) => {
      vi.useFakeTimers();
      const f = await connected();
      const lost = failure(
        f.client.request(
          "task.registry.edit",
          {},
          { operationId: "effect", timeoutMs: 8000 },
        ),
      );
      await vi.advanceTimersByTimeAsync(23_000);
      expect(f.client.verifiedContext).toBeDefined();
      if (answered) f.reply(f.asked("core.status")[0]!);
      await vi.advanceTimersByTimeAsync(lostAtMillis - 23_000);
      expect(await lost).toMatchObject({
        state: "unknown",
        code: "response_timeout",
      });
      expect(() => f.client.verifiedContext).toThrow("backend_unavailable");
      expect(f.asked("task.registry.edit")).toHaveLength(1);
      expect(f.asked("core.status")).toHaveLength(1);
    },
  );

  it.each(
    Object.keys(methodKinds).filter(
      (method) =>
        methodKinds[method as keyof typeof methodKinds] === "effect" &&
        !answeredInOrder(method),
    ),
  )(
    "ends the client at the limit of %s, which no order holds for",
    async (method) => {
      vi.useFakeTimers();
      const f = await connected();
      const lost = failure(
        f.client.request(
          method,
          {},
          { operationId: "effect", timeoutMs: 8000 },
        ),
      );
      await vi.advanceTimersByTimeAsync(23_000);
      expect(await lost).toMatchObject({ code: "response_timeout" });
      expect(() => f.client.verifiedContext).toThrow("backend_unavailable");
      expect(f.asked("core.status")).toHaveLength(0);
    },
  );

  it.each(["its child ends", "its pipe closes"])(
    "loses a waiting effect at once when %s",
    async (how) => {
      vi.useFakeTimers();
      const f = await connected();
      const lost = failure(
        f.client.request(
          "task.registry.edit",
          {},
          { operationId: "effect", timeoutMs: 8000 },
        ),
      );
      await vi.advanceTimersByTimeAsync(24_000);
      expect(f.client.verifiedContext).toBeDefined();
      if (how === "its child ends") f.child.emit("close", null, "SIGKILL");
      else f.child.stdout.end();
      await vi.advanceTimersByTimeAsync(0);
      expect(await lost).toMatchObject({ state: "unknown" });
    },
  );

  it("lets no effect wait past its limit while somebody hurries", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const edit = () =>
      f.client.request(
        "task.registry.edit",
        {},
        { operationId: "effect", timeoutMs: 8000 },
      );
    // One hold that was let go, twice, leaves the wait as it was.
    const release = f.client.hurry();
    release();
    release();
    const slow = edit();
    await vi.advanceTimersByTimeAsync(22_999);
    f.client.hurry()();
    await vi.advanceTimersByTimeAsync(1);
    for (const request of [...f.sent]) f.reply(request);
    await expect(slow).resolves.toMatchObject({ status: "ok" });
    const held = failure(edit());
    f.client.hurry();
    await vi.advanceTimersByTimeAsync(22_999);
    expect(f.client.verifiedContext).toBeDefined();
    await vi.advanceTimersByTimeAsync(1);
    expect(await held).toMatchObject({ code: "response_timeout" });
    expect(f.asked("core.status")).toHaveLength(1);
  });

  it("ends the wait of an effect that is past its limit when somebody hurries", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const lost = failure(
      f.client.request(
        "task.registry.edit",
        {},
        { operationId: "effect", timeoutMs: 8000 },
      ),
    );
    await vi.advanceTimersByTimeAsync(23_000);
    expect(f.client.verifiedContext).toBeDefined();
    f.client.hurry();
    expect(() => f.client.verifiedContext).toThrow("backend_unavailable");
    expect(await lost).toMatchObject({
      state: "unknown",
      code: "response_timeout",
    });
  });

  it("shuts out only its own method when it is never answered", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const next = "computer.settings.document.next";
    const wait = () =>
      f.client.request(
        next,
        { after: "0", deadlineMillis: "1" },
        { timeoutMs: 100, late: () => {} },
      );
    for (let index = 0; index < 16; index += 1) {
      const expired = failure(wait());
      await vi.advanceTimersByTimeAsync(101);
      expect(await expired).toBeInstanceOf(ReadExpiredError);
      f.reply(f.asked("core.status").at(-1)!);
      await vi.advanceTimersByTimeAsync(0);
    }
    await expect(wait()).rejects.toMatchObject({ code: "backpressure" });
    const other = f.client.request(
      "computer.connector.observe",
      {},
      { late: () => {} },
    );
    f.reply(f.asked("computer.connector.observe")[0]!);
    await expect(other).resolves.toMatchObject({ status: "ok" });
    f.reply(f.asked(next)[0]!, { sequence: "1", served: "none" });
    await vi.advanceTimersByTimeAsync(0);
    const admitted = wait();
    f.reply(f.asked(next).at(-1)!, { sequence: "1", served: "none" });
    await expect(admitted).resolves.toMatchObject({ status: "ok" });
  });

  it("counts the calls that could still expire alone", async () => {
    const f = await connected();
    const reads = Array.from({ length: 16 }, () => f.client.request(read, {}));
    await expect(f.client.request(read, {})).rejects.toMatchObject({
      code: "backpressure",
    });
    expect(f.asked(read)).toHaveLength(16);
    const other = f.client.request("task.registry.steps", {});
    for (const request of [...f.sent]) f.reply(request);
    await Promise.all([...reads, other]);
    const next = f.client.request(read, {});
    f.reply(f.sent.at(-1)!);
    await expect(next).resolves.toMatchObject({ status: "ok" });
  });

  it.each(["its timer ran", "its timer was held up"])(
    "still takes a quiet answer to a poll with a receiver after %s",
    async (order) => {
      vi.useFakeTimers();
      const f = await connected();
      const next = "computer.settings.document.next";
      const late = vi.fn();
      const waited = f.client.request(
        next,
        { after: "0", deadlineMillis: "1" },
        { timeoutMs: 100, late },
      );
      if (order === "its timer ran") vi.advanceTimersByTime(100);
      else vi.setSystemTime(Date.now() + 100);
      const quiet = {
        status: "unavailable",
        code: "settings_document_quiet",
      } as const;
      f.reply(f.asked(next)[0]!, {}, quiet);
      await expect(waited).resolves.toMatchObject(quiet);
      expect(late).not.toHaveBeenCalled();
      expect(f.client.verifiedContext.backendGeneration).toBe("backend");
    },
  );
});
