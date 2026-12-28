import { EventEmitter } from "node:events";
import { PassThrough, Writable } from "node:stream";
import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  behindSaveMillis,
  Client,
  ReadExpiredError,
  engineEnvironment,
  spawnCore,
  unstatedProfile,
  type NativeCoreLaunch,
  type BackendLifecycleObservation,
} from "./client.ts";
import { StartAbandoned } from "./abandon.ts";
import { Decoder, frame } from "./frame.ts";
import {
  answeredInOrder,
  methodKinds,
  type Json,
  type Request,
} from "./wire.ts";

vi.mock("node:child_process", () => ({ spawn: vi.fn() }));

// A simulated child proves launch mapping and resource lifetime only. It does
// not prove native profile identity, actual process cleanup or Go admission.
function fixture(closeOnEnd = true) {
  const child = Object.assign(new EventEmitter(), {
    pid: 123,
    exitCode: null,
    signalCode: null,
    stdin: new PassThrough(),
    stdout: new PassThrough(),
    stderr: new PassThrough(),
    kill: vi.fn(() => true),
  });
  if (closeOnEnd)
    child.stdin.once("finish", () => child.emit("close", 0, null));
  vi.mocked(spawn).mockReturnValue(
    child as unknown as ChildProcessWithoutNullStreams,
  );
  const handshake = vi.spyOn(Client.prototype, "handshake").mockResolvedValue({
    protocolMajor: 1,
    protocolMinor: 0,
    buildId: "test",
    profileId: "profile",
    backendGeneration: "generation",
    capabilities: [],
    maxFrameBytes: 1048576,
  });
  const native: NativeCoreLaunch = {
    stateDirectory: "/private/state",
    home: "/Users/owner",
    ownerId: "owner",
    computerId: "computer",
  };
  return { child, handshake, native };
}
// A client over a framed in-memory peer that answers the handshake alone. It
// proves the client's rules, not what Go does.
function scripted(
  said: Readonly<Record<string, Json>> = {},
  observed?: (observation: BackendLifecycleObservation) => void,
  owned = true,
) {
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
          ...said,
        });
    }),
  );
  const client = new Client(
    child as unknown as ChildProcessWithoutNullStreams,
    owned,
    observed,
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
async function connected(...given: Parameters<typeof scripted>) {
  const f = scripted(...given);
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

// The hello of a version 2 profile says it takes mutations, another nothing.
it.each([
  [{ profileMutations: true }, true],
  [{}, false],
])(
  "reads from the hello %j whether mutations are taken",
  async (said, taken) => {
    const f = await connected(said);
    expect(f.client.verifiedProfileMutations).toBe(taken);
  },
);

describe("response correlation evidence", () => {
  const read = "task.registry.read";
  function expectFailure(
    client: Client,
    lane: string,
    mismatch: string,
    detail: Record<string, string> = {},
  ) {
    expect(client.lifecycleObservations).toStrictEqual([
      {
        source: "go-backend",
        event: "failure",
        phase: "active",
        code: "crossed_response_context",
        state: "outcome_unknown",
        correlation: { lane, mismatch, ...detail },
        exitCode: null,
        signal: null,
        forced: false,
        hostLifetimeId: null,
        childLaunchId: null,
      },
    ]);
  }

  it.each(["operation", "profile", "generation", "request"])(
    "classifies a pending %s mismatch without retaining peer values",
    async (mismatch) => {
      const f = await connected();
      const edit = failure(
        f.client.request("task.registry.edit", {}, { operationId: "edit-221" }),
      );
      const concurrent = failure(f.client.request(read, {}));
      const { id } = f.asked("task.registry.edit")[0]!;
      f.child.stdout.write(
        frame({
          jsonrpc: "2.0",
          id,
          result: {
            status: "ok",
            data: {},
            requestId: mismatch === "request" ? "request-803" : id,
            operationId: mismatch === "operation" ? "edit-222" : "edit-221",
            context: {
              profileId: mismatch === "profile" ? "profile-913" : "profile",
              backendGeneration:
                mismatch === "generation" ? "backend-711" : "backend",
            },
          },
        }),
      );
      for (const error of await Promise.all([edit, concurrent]))
        expect(error).toMatchObject({
          state: "unknown",
          code: "crossed_response_context",
        });
      expectFailure(
        f.client,
        "pending",
        mismatch,
        mismatch === "operation"
          ? { activity: "task", operation: "different" }
          : {},
      );
    },
  );

  it.each([
    "poll first",
    "stop first",
    "missing",
    "unexpected",
    "other-pending",
  ])(
    "keeps the original poll and stop separate during Quit (%s)",
    async (order) => {
      const f = await connected();
      const poll = f.client.request(
        "chat.browser.next",
        { deadlineMillis: String(Date.now() + 14000) },
        { id: "poll-813" },
      );
      const stop = f.client.request(
        "computer.connector.stop",
        { kind: "quit" },
        { id: "stop-228", operationId: "effect-887" },
      );
      const read = f.asked("chat.browser.next")[0]!;
      const command = f.asked("computer.connector.stop")[0]!;
      expect(read.params).not.toHaveProperty("operationId");
      expect(command.params.operationId).toBe("effect-887");
      if (order === "poll first" || order === "stop first") {
        for (const original of order === "poll first"
          ? [read, command]
          : [command, read])
          f.reply(original);
        expect(await poll).toMatchObject({
          status: "ok",
          requestId: "poll-813",
        });
        expect(await poll).not.toHaveProperty("operationId");
        expect(await stop).toMatchObject({
          status: "ok",
          requestId: "stop-228",
          operationId: "effect-887",
        });
        expect(f.client.lifecycleObservations).toEqual([]);
      } else {
        const declined = Promise.all([failure(poll), failure(stop)]);
        const request = order === "missing" ? command : read;
        f.child.stdout.write(
          frame({
            jsonrpc: "2.0",
            id: request.id,
            result: {
              requestId: request.id,
              status: "ok",
              data: {},
              context: { profileId: "profile", backendGeneration: "backend" },
              ...(order === "missing"
                ? {}
                : {
                    operationId:
                      order === "other-pending"
                        ? command.params.operationId
                        : "stray-990",
                  }),
            },
          }),
        );
        for (const error of await declined)
          expect(error).toMatchObject({
            state: "unknown",
            code: "crossed_response_context",
          });
        expectFailure(f.client, "pending", "operation", {
          activity: order === "missing" ? "connection" : "browser-wait",
          operation: order,
        });
      }
      expect(f.sent).toHaveLength(2);
    },
  );

  it("distinguishes a browser response from a poll when an operation is omitted", async () => {
    const f = await connected();
    const waiting = failure(
      f.client.request("chat.browser.reply", {}, { operationId: "reply-370" }),
    );
    const request = f.asked("chat.browser.reply")[0]!;
    f.reply({ ...request, params: { body: {} } });
    expect(await waiting).toMatchObject({
      state: "unknown",
      code: "crossed_response_context",
    });
    expectFailure(f.client, "pending", "operation", {
      activity: "browser-response",
      operation: "missing",
    });
  });

  it("classifies a late wire fault without retaining the expired read or error details", async () => {
    vi.useFakeTimers();
    const f = await connected();
    const late = vi.fn();
    const expired = failure(
      f.client.request(read, {}, { id: "read-512", late }),
    );
    await vi.advanceTimersByTimeAsync(2000);
    expect(await expired).toBeInstanceOf(ReadExpiredError);
    const concurrent = failure(f.client.request(read, {}));
    f.child.stdout.write(
      frame({
        jsonrpc: "2.0",
        id: f.asked(read)[0]!.id,
        error: {
          code: -32603,
          message: "private task details",
          data: { taskId: "task-723" },
        },
      }),
    );
    expect(await concurrent).toMatchObject({
      state: "unknown",
      code: "crossed_response_context",
    });
    expect(late).not.toHaveBeenCalled();
    expectFailure(f.client, "expired-call", "fault");
  });

  it("keeps a correlated refusal local to the pending read", async () => {
    const f = await connected();
    const refused = f.client.request(read, {});
    const concurrent = f.client.request(read, {});
    f.reply(
      f.asked(read)[0]!,
      {},
      { status: "unavailable", code: "registry_busy" },
    );
    f.reply(f.asked(read)[1]!);
    await expect(refused).resolves.toMatchObject({
      status: "unavailable",
      code: "registry_busy",
    });
    await expect(concurrent).resolves.toMatchObject({ status: "ok" });
    expect(f.client.lifecycleObservations).toEqual([]);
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

describe("the handshake", () => {
  it("ends the connection when another engine answers", async () => {
    const f = scripted({ buildId: "other" });
    await expect(f.connect()).rejects.toMatchObject({
      state: "refused",
      code: "wrong_backend_identity",
    });
    expect(f.client.lifecycleObservations).toMatchObject([
      { event: "failure", phase: "startup", code: "wrong_backend_identity" },
    ]);
    await expect(f.client.request("core.status", {})).rejects.toMatchObject({
      code: "handshake_required",
    });
  });

  it("ends the connection when it is refused", async () => {
    const f = scripted();
    f.child.stdin.removeAllListeners("data");
    f.child.stdin.on("data", (bytes: Buffer) =>
      new Decoder().push(bytes, (value) =>
        f.child.stdout.write(
          frame({
            jsonrpc: "2.0",
            id: (value as Request).id,
            error: { code: -32600, message: "not_admitted" },
          }),
        ),
      ),
    );
    await expect(f.connect()).rejects.toMatchObject({
      state: "refused",
      code: "not_admitted",
    });
    expect(f.client.lifecycleObservations).toMatchObject([
      { event: "failure", phase: "startup", code: "handshake_refused" },
    ]);
  });

  it("is asked once, and nothing is asked before it", async () => {
    const f = scripted();
    await expect(f.client.request("core.status", {})).rejects.toMatchObject({
      code: "handshake_required",
    });
    const first = f.connect();
    await expect(f.connect()).rejects.toMatchObject({
      code: "already_connected",
    });
    await first;
    await expect(f.connect()).rejects.toMatchObject({
      code: "already_connected",
    });
    expect(f.sent).toEqual([]);
  });
});

describe("the events of the engine", () => {
  const event = (sequence: string, stream = "status") =>
    frame({
      jsonrpc: "2.0",
      method: "core.event",
      params: {
        context: { profileId: "profile", backendGeneration: "backend" },
        stream,
        sequence,
        kind: "changed",
        data: {},
      },
    });

  it("are told in order to each listener that did not fail", async () => {
    const f = await connected();
    const told: string[] = [];
    f.client.subscribe(({ sequence }) => {
      told.push(`failing ${sequence}`);
      throw new Error("a listener's own failure");
    });
    f.client.subscribe(({ sequence }, stale) =>
      told.push(`${sequence}${stale ? " stale" : ""}`),
    );
    f.client.subscribe(() => told.push("removed"))();
    f.child.stdout.write(event("1"));
    f.child.stdout.write(event("3"));
    expect(told).toEqual(["failing 1", "1", "3 stale"]);
    const rest = Array.from({ length: 31 }, () => f.client.subscribe(() => {}));
    expect(() => f.client.subscribe(() => {})).toThrow("observer_budget");
    rest[0]!();
    f.client.subscribe(() => {});
  });

  it("are told to nobody once the connection ended", async () => {
    const f = await connected();
    const told = vi.fn();
    f.client.subscribe(told);
    f.child.stdout.write(event("1", "other"));
    f.child.stdout.write(Buffer.concat([event("1", "other"), event("1")]));
    expect(told).toHaveBeenCalledTimes(1);
    expect(f.client.lifecycleObservations).toMatchObject([
      { event: "failure", phase: "active", code: "event_sequence_regression" },
    ]);
  });
});

describe("what the end of a connection leaves", () => {
  it("tells the loss first, then why, then each request, and then closes the pipe", async () => {
    const order: string[] = [];
    const f = await connected({}, ({ event }) => order.push(event));
    const end = f.child.stdin.end.bind(f.child.stdin);
    vi.spyOn(f.child.stdin, "end").mockImplementation((() => {
      order.push("pipe closed");
      return end();
    }) as typeof end);
    f.client.onLost(() => {
      expect(() => f.client.verifiedContext).toThrow("backend_unavailable");
      order.push("lost");
    });
    const waited = f.client
      .request("core.status", {})
      .catch(() => order.push("rejected"));
    f.child.stdout.emit("end");
    expect(order).toEqual(["lost", "failure", "pipe closed"]);
    await waited;
    expect(order.at(-1)).toBe("rejected");
  });

  it("tells the end once the exit is held and the cleanup is over", async () => {
    const f = await connected();
    const seen: unknown[] = [];
    f.client.onEnded(() => seen.push(f.client.ended, f.client.cleanupState));
    expect(f.client.ended).toBe(false);
    f.child.emit("close", 1, null);
    expect(seen).toEqual([]);
    await vi.waitFor(() => expect(seen).toEqual([true, "confirmed"]));
  });

  it("leaves no timer after a close, whatever was still awaited", async () => {
    vi.useFakeTimers();
    const f = await connected();
    f.child.stdin.once("finish", () => f.child.emit("close", 0, null));
    const lost = [
      // Past its limit and waiting for the question.
      f.client.request(
        "task.registry.edit",
        {},
        { operationId: "effect", timeoutMs: 1 },
      ),
    ].map(failure);
    await vi.advanceTimersByTimeAsync(behindSaveMillis + 1);
    expect(f.asked("core.status")).toHaveLength(1);
    lost.push(
      failure(f.client.request("task.registry.read", {})),
      // Its time is over, and its last turn has not come.
      failure(
        f.client.request(
          "chat.browser.next",
          { deadlineMillis: "1" },
          { timeoutMs: 1 },
        ),
      ),
    );
    vi.advanceTimersByTime(1);
    expect(vi.getTimerCount()).toBeGreaterThan(3);
    await f.client.close();
    for (const error of await Promise.all(lost))
      expect(error).toMatchObject({ state: "unknown", code: "client_closed" });
    await vi.advanceTimersByTimeAsync(0);
    expect(vi.getTimerCount()).toBe(0);
    expect(f.child.kill).not.toHaveBeenCalled();
  });

  it("lets go of a child that is not its own, and leaves it running", async () => {
    const f = await connected({}, undefined, false);
    await f.client.close();
    for (const [source, event] of [
      [f.child.stdout, "data"],
      [f.child.stderr, "data"],
      [f.child, "error"],
      [f.child, "close"],
    ] as const)
      expect(source.listenerCount(event)).toBe(0);
    expect(f.child.stdin.writableEnded).toBe(false);
    expect(f.child.kill).not.toHaveBeenCalled();
    expect(f.client.cleanupState).toBe("none");
  });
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

describe("inherited Shell startup metadata", () => {
  function setup(pipe: Writable = new PassThrough()) {
    const f = fixture();
    Object.assign(f.child, {
      stdio: [f.child.stdin, f.child.stdout, f.child.stderr, pipe],
    });
    const native: NativeCoreLaunch = {
      ...f.native,
      hostLifetimeId: "host-one",
      childLaunchId: "child-one",
      shellMetadata: Buffer.from("synthetic startup metadata"),
    };
    return { ...f, native, pipe };
  }
  it("starts the engine without another trust store", () => {
    const given = {
      PATH: "/bin",
      TZ: "Europe/Lisbon",
      SSL_CERT_FILE: "/other.pem",
      SSL_CERT_DIR: "/other",
    };
    expect(engineEnvironment(given)).toEqual({
      PATH: "/bin",
      TZ: "Europe/Lisbon",
    });
    expect(given.SSL_CERT_FILE).toBe("/other.pem");
  });
  it("copies bytes to descriptor 3 once, before the same child handshake", async () => {
    const f = setup();
    const chunks: Buffer[] = [];
    f.pipe.on("data", (bytes: Buffer) => chunks.push(bytes));
    const pending = spawnCore(
      "/owned/backend",
      "profile",
      "test",
      1000,
      f.native,
    );
    f.native.shellMetadata!.fill(0);
    const client = await pending;
    expect(Buffer.concat(chunks).toString()).toBe("synthetic startup metadata");
    expect(vi.mocked(spawn).mock.calls[0]?.[1]).toContain("--shell-support-fd");
    expect(vi.mocked(spawn).mock.calls[0]?.[2]).toEqual({
      env: engineEnvironment(process.env),
      stdio: ["pipe", "pipe", "pipe", "pipe"],
    });
    expect(JSON.stringify(vi.mocked(spawn).mock.calls)).not.toContain(
      "synthetic startup metadata",
    );
    expect(f.handshake).toHaveBeenCalledTimes(1);
    expect(f.child.stdin.readableLength).toBe(0);
    expect(() =>
      f.pipe.emit("error", new Error("late private diagnostic")),
    ).not.toThrow();
    await client.close();
    expect(spawn).toHaveBeenCalledTimes(1);
  });
  it("preserves Shell descriptor 3 with the optional selected-read arguments", async () => {
    const f = setup();
    const client = await spawnCore("/owned/backend", "profile", "test", 1000, {
      ...f.native,
      codexRead: { hostId: "codex", trustedTemp: "/app/tmp" },
    });
    const args = vi.mocked(spawn).mock.calls[0]![1]!;
    expect(args.slice(-6)).toEqual([
      "--codex-read-host",
      "codex",
      "--codex-read-temp",
      "/app/tmp",
      "--shell-support-fd",
      "3",
    ]);
    expect(vi.mocked(spawn).mock.calls[0]![2]).toEqual({
      env: engineEnvironment(process.env),
      stdio: ["pipe", "pipe", "pipe", "pipe"],
    });
    await client.close();
  });
  it.each([true, false])(
    "gives the engine the launcher's pipes as 4 and 5, with Shell metadata %s",
    async (shell) => {
      const f = setup();
      const { shellMetadata, ...plain } = f.native;
      const client = await spawnCore(
        "/owned/backend",
        "profile",
        "test",
        1000,
        {
          ...plain,
          ...(shell ? { shellMetadata: shellMetadata! } : {}),
          desktopLifetime: [7, 8],
        },
      );
      const [, args, options] = vi.mocked(spawn).mock.calls[0]!;
      expect(args!.join(" ")).toContain("--desktop-lifetime-fds 4,5");
      expect(options.stdio).toEqual([
        "pipe",
        "pipe",
        "pipe",
        shell ? "pipe" : "ignore",
        7,
        8,
      ]);
      await client.close();
    },
  );
  it("rejects a missing lifetime or oversized metadata before spawn", async () => {
    for (const override of [
      { hostLifetimeId: undefined, childLaunchId: undefined },
      { shellMetadata: Buffer.alloc(0) },
      { shellMetadata: Buffer.alloc(256 * 1024 + 1) },
    ]) {
      vi.mocked(spawn).mockClear();
      const f = setup();
      const input = { ...f.native, ...override } as NativeCoreLaunch;
      await expect(
        spawnCore("/owned/backend", "profile", "test", 1000, input),
      ).rejects.toMatchObject({ code: "invalid_shell_launch_metadata" });
      expect(spawn).not.toHaveBeenCalled();
    }
  });
  it("closes only the original child when delivery fails", async () => {
    const pipe = new Writable({
      write(_bytes, _encoding, done) {
        done(new Error("private failure"));
      },
    });
    const f = setup(pipe);
    await expect(
      spawnCore("/owned/backend", "profile", "test", 1000, f.native),
    ).rejects.toMatchObject({ code: "shell_metadata_delivery_failed" });
    expect(f.handshake).not.toHaveBeenCalled();
    expect(spawn).toHaveBeenCalledTimes(1);
  });
  it("bounds a stalled write without renewing startup", async () => {
    vi.useFakeTimers();
    const f = setup(
      new Writable({
        write() {
          /* Deliberately never acknowledge. */
        },
      }),
    );
    const rejected = expect(
      spawnCore("/owned/backend", "profile", "test", 100, f.native),
    ).rejects.toMatchObject({ code: "shell_metadata_delivery_failed" });
    await vi.advanceTimersByTimeAsync(101);
    await rejected;
    expect(f.handshake).not.toHaveBeenCalled();
    expect(spawn).toHaveBeenCalledTimes(1);
  });
  it("subtracts delivery time from the original handshake budget", async () => {
    vi.useFakeTimers();
    const f = setup(
      new Writable({
        write(_bytes, _encoding, done) {
          setTimeout(done, 25);
        },
      }),
    );
    const pending = spawnCore(
      "/owned/backend",
      "profile",
      "test",
      100,
      f.native,
    );
    await vi.advanceTimersByTimeAsync(25);
    const client = await pending;
    expect(f.handshake.mock.calls[0]?.[1]).toBeGreaterThan(0);
    expect(f.handshake.mock.calls[0]?.[1]).toBeLessThanOrEqual(75);
    // What the delivery took is not taken from a start that says it reads.
    expect(f.handshake.mock.calls[0]?.[2]).toBe(100);
    await client.close();
  });
});

describe("native backend launch binding", () => {
  it.each([
    { exitCode: null, signal: "SIGTERM" as const },
    { exitCode: 0, signal: null },
    { exitCode: 17, signal: null },
  ])(
    "reports spontaneous original backend death ($exitCode/$signal) without qualifying shutdown",
    async ({ exitCode, signal }) => {
      const { child } = fixture(false);
      const diagnostic = vi.fn();
      const identity = {
        hostLifetimeId: "host-one",
        childLaunchId: "child-one",
      };
      const client = new Client(
        child as unknown as ChildProcessWithoutNullStreams,
        true,
        diagnostic,
        identity,
      );
      const decoder = new Decoder();
      child.stdin.on("data", (bytes: Buffer) =>
        decoder.push(bytes, (request: unknown) => {
          const original = request as { id: string };
          child.stdout.write(
            frame({
              jsonrpc: "2.0",
              id: original.id,
              result: {
                status: "ok",
                requestId: original.id,
                context: { profileId: "profile", backendGeneration: "backend" },
                data: {
                  protocolMajor: 1,
                  protocolMinor: 0,
                  buildId: "build",
                  profileId: "profile",
                  backendGeneration: "backend",
                  capabilities: [],
                  maxFrameBytes: 1048576,
                },
              },
            }),
          );
        }),
      );
      vi.mocked(Client.prototype.handshake).mockRestore();
      await client.handshake(
        {
          protocolMajor: 1,
          protocolMinor: 0,
          buildId: "build",
          profileId: "profile",
        },
        1000,
      );
      identity.hostLifetimeId = "mutated-host";
      child.stderr.write("private account transcript secret path");
      child.emit("close", exitCode, signal);
      expect(diagnostic.mock.calls[0]?.[0]).toEqual({
        source: "go-backend",
        phase: "active",
        event: "child-close",
        code: "backend_child_closed",
        state: "observed",
        exitCode,
        signal,
        forced: false,
        hostLifetimeId: "host-one",
        childLaunchId: "child-one",
      });
      expect(client.lifecycleObservations).toHaveLength(2);
      expect(Object.isFrozen(client.lifecycleObservations[0])).toBe(true);
      expect(JSON.stringify(diagnostic.mock.calls)).not.toMatch(
        /private|account|transcript|secret|path|mutated/,
      );
      await client.close();
      expect(child.kill).not.toHaveBeenCalled();
    },
  );
  it("records only the actual terminal fact for a quiescent requested close", async () => {
    const { native } = fixture();
    const diagnostic = vi.fn();
    const client = await spawnCore("/owned/backend", "profile", "test", 1000, {
      ...native,
      onLifecycleObservation: diagnostic,
    });
    expect(await client.closeAndObserve()).toEqual({
      exitCode: 0,
      signal: null,
      forced: false,
    });
    expect(
      diagnostic.mock.calls.map(([value]) => [
        value.phase,
        value.event,
        value.state,
      ]),
    ).toEqual([["closing", "child-close", "observed"]]);
    expect(diagnostic.mock.calls[0]?.[0].code).toBe(
      "backend_requested_clean_exit",
    );
  });
  it("retains UNKNOWN for a request still pending at requested close", async () => {
    const { child } = fixture();
    vi.mocked(Client.prototype.handshake).mockRestore();
    const diagnostic = vi.fn();
    const client = new Client(
      child as unknown as ChildProcessWithoutNullStreams,
      true,
      diagnostic,
    );
    const pending = expect(
      client.handshake(
        {
          protocolMajor: 1,
          protocolMinor: 0,
          buildId: "test",
          profileId: "profile",
        },
        1000,
      ),
    ).rejects.toMatchObject({ state: "unknown", code: "client_closed" });
    await client.close();
    await pending;
    expect(diagnostic.mock.calls[0]?.[0]).toMatchObject({
      phase: "closing",
      event: "failure",
      code: "client_closed",
      state: "outcome_unknown",
    });
  });
  it("preserves requested-close and cleanup UNKNOWN evidence through late close and throwing sink", async () => {
    vi.useFakeTimers();
    const { child, native } = fixture(false);
    const diagnostic = vi.fn<
      (observation: BackendLifecycleObservation) => void
    >(() => {
      throw new Error("private diagnostic failure");
    });
    const client = await spawnCore("/owned/backend", "profile", "test", 1000, {
      ...native,
      hostLifetimeId: "host-one",
      childLaunchId: "child-one",
      onLifecycleObservation: diagnostic,
    });
    const closing = expect(client.closeAndObserve()).rejects.toMatchObject({
      code: "backend_cleanup_unconfirmed",
    });
    await vi.advanceTimersByTimeAsync(6001);
    await closing;
    expect(
      diagnostic.mock.calls.map(([value]) => [
        value.phase,
        value.event,
        value.code,
      ]),
    ).toEqual([["closing", "cleanup-unknown", "backend_cleanup_unconfirmed"]]);
    child.emit("close", 0, null);
    expect(diagnostic.mock.calls[1]?.[0]).toMatchObject({
      phase: "closing",
      event: "child-close",
      exitCode: 0,
      signal: null,
      forced: true,
    });
    await expect(client.closeAndObserve()).rejects.toMatchObject({
      code: "backend_cleanup_unconfirmed",
    });
    expect(diagnostic).toHaveBeenCalledTimes(2);
    expect(child.kill).toHaveBeenCalledExactlyOnceWith("SIGKILL");
  });
  it("retains startup failure and sanitizes malformed terminal diagnostic facts", async () => {
    const { child } = fixture(false);
    const diagnostic = vi.fn();
    const client = new Client(
      child as unknown as ChildProcessWithoutNullStreams,
      true,
      diagnostic,
    );
    child.emit("error", new Error("private credential content"));
    expect(diagnostic.mock.calls[0]?.[0]).toMatchObject({
      phase: "startup",
      event: "failure",
      code: "backend_unavailable",
      state: "outcome_unknown",
    });
    child.emit("close", Number.NaN, "private signal content");
    expect(diagnostic.mock.calls[1]?.[0]).toMatchObject({
      phase: "startup",
      event: "child-close",
      state: "outcome_unknown",
      exitCode: null,
      signal: null,
    });
    expect(JSON.stringify(diagnostic.mock.calls)).not.toMatch(
      /private|credential/,
    );
    await client.close();
    expect(child.kill).not.toHaveBeenCalled();
  });
  it("isolates rejected async lifecycle diagnostics from original backend closure", async () => {
    const { child } = fixture(false);
    const diagnostic = vi.fn(async () => {
      throw new Error("private async diagnostic failure");
    });
    const client = new Client(
      child as unknown as ChildProcessWithoutNullStreams,
      true,
      diagnostic,
    );
    child.emit("close", 17, null);
    await client.close();
    await Promise.resolve();
    expect(diagnostic).toHaveBeenCalledTimes(2);
    expect(client.lifecycleObservations[0]).toMatchObject({
      phase: "startup",
      event: "child-close",
      exitCode: 17,
      signal: null,
    });
    expect(child.kill).not.toHaveBeenCalled();
  });
  it("retains the exact close event independently of mutable child status fields", async () => {
    const { child, native } = fixture();
    const client = await spawnCore(
      "/owned/backend",
      "profile",
      "test",
      1000,
      native,
    );
    const observed = await client.closeAndObserve();
    expect(observed).toEqual({ exitCode: 0, signal: null, forced: false });
    expect(Object.isFrozen(observed)).toBe(true);
    Object.assign(child, { exitCode: 9, signalCode: "SIGTERM" });
    expect(await client.closeAndObserve()).toBe(observed);
    expect(child.kill).not.toHaveBeenCalled();
  });
  it("does not promote exitCode properties to an observed terminal event", async () => {
    const { child, native } = fixture(false);
    const client = await spawnCore(
      "/owned/backend",
      "profile",
      "test",
      1000,
      native,
    );
    Object.assign(child, { exitCode: 0 });
    await expect(client.closeAndObserve()).rejects.toMatchObject({
      code: "backend_terminal_unobserved",
    });
    child.emit("close", 0, null);
    await expect(client.closeAndObserve()).rejects.toMatchObject({
      code: "backend_terminal_unobserved",
    });
    expect(child.kill).not.toHaveBeenCalled();
  });
  it("reports signal termination without converting it to normal exit", async () => {
    const { child, native } = fixture(false);
    const client = await spawnCore(
      "/owned/backend",
      "profile",
      "test",
      1000,
      native,
    );
    child.emit("close", null, "SIGTERM");
    expect(await client.closeAndObserve()).toEqual({
      exitCode: null,
      signal: "SIGTERM",
      forced: false,
    });
  });
  it("retains a forced termination attempt even if the child later reports exit zero", async () => {
    vi.useFakeTimers();
    const { child, native } = fixture(false);
    const client = await spawnCore(
      "/owned/backend",
      "profile",
      "test",
      1000,
      native,
    );
    const closing = client.closeAndObserve();
    await vi.advanceTimersByTimeAsync(4999);
    expect(child.kill).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(child.kill).toHaveBeenCalledExactlyOnceWith("SIGKILL");
    child.emit("close", 0, null);
    expect(await closing).toEqual({ exitCode: 0, signal: null, forced: true });
    await client.closeAndObserve();
    expect(child.kill).toHaveBeenCalledTimes(1);
  });
  it("keeps terminal timeout unknown after a late close event", async () => {
    vi.useFakeTimers();
    const { child, native } = fixture(false);
    const client = await spawnCore(
      "/owned/backend",
      "profile",
      "test",
      1000,
      native,
    );
    const closing = expect(client.closeAndObserve()).rejects.toMatchObject({
      code: "backend_cleanup_unconfirmed",
    });
    await vi.advanceTimersByTimeAsync(6001);
    await closing;
    child.emit("close", 0, null);
    await expect(client.closeAndObserve()).rejects.toMatchObject({
      code: "backend_cleanup_unconfirmed",
    });
  });
  it("cannot observe an unowned process through cleanup", async () => {
    const { child } = fixture(false);
    const client = new Client(
      child as unknown as ChildProcessWithoutNullStreams,
    );
    await expect(client.closeAndObserve()).rejects.toMatchObject({
      code: "backend_child_not_owned",
    });
    expect(child.kill).not.toHaveBeenCalled();
    await client.close();
  });
  it("names the state directory and the native identity alone", async () => {
    const { native } = fixture();
    const client = await spawnCore(
      "/owned/backend",
      unstatedProfile,
      "test",
      1000,
      native,
    );
    expect(spawn).toHaveBeenCalledExactlyOnceWith(
      "/owned/backend",
      [
        "serve",
        "--state-directory",
        "/private/state",
        "--owner",
        "owner",
        "--computer",
        "computer",
        "--home",
        "/Users/owner",
      ],
      {
        env: engineEnvironment(process.env),
        stdio: ["pipe", "pipe", "pipe"],
      },
    );
    await client.close();
    await client.close();
    expect(client.cleanupState).toBe("confirmed");
  });
  it("tells the caller before it spawns, and spawns nothing when that refuses", async () => {
    const { native } = fixture();
    const refusal = new Error("not now");
    const beforeSpawn = vi.fn(() => {
      throw refusal;
    });
    await expect(
      spawnCore("/owned/backend", "profile", "test", 1000, {
        ...native,
        beforeSpawn,
      }),
    ).rejects.toBe(refusal);
    expect(beforeSpawn).toHaveBeenCalledTimes(1);
    expect(spawn).not.toHaveBeenCalled();
  });
  it.each(["state", undefined])(
    "refuses a state directory that is no absolute path: %s",
    async (stateDirectory) => {
      const { native } = fixture();
      await expect(
        spawnCore("/owned/backend", "profile", "test", 1000, {
          ...native,
          stateDirectory,
        } as NativeCoreLaunch),
      ).rejects.toMatchObject({ code: "invalid_native_launch" });
      expect(spawn).not.toHaveBeenCalled();
    },
  );
  it.each(["invalid identity", "", undefined])(
    "rejects malformed owner %s before spawning",
    async (ownerId) => {
      const { native } = fixture();
      await expect(
        spawnCore("/owned/backend", "profile", "test", 1000, {
          ...native,
          ownerId,
        } as NativeCoreLaunch),
      ).rejects.toMatchObject({ code: "invalid_native_launch" });
      expect(spawn).not.toHaveBeenCalled();
    },
  );
  it("cleans the exact child after known handshake refusal", async () => {
    const { native, handshake } = fixture();
    const original = new Error("handshake refused");
    handshake.mockRejectedValue(original);
    await expect(
      spawnCore("/owned/backend", "profile", "test", 1000, native),
    ).rejects.toBe(original);
    expect(spawn).toHaveBeenCalledTimes(1);
  });
  it("keeps an unknown child termination unknown", async () => {
    vi.useFakeTimers();
    const { native } = fixture(false);
    const client = await spawnCore(
      "/owned/backend",
      "profile",
      "test",
      1000,
      native,
    );
    const closing = expect(client.close()).rejects.toMatchObject({
      code: "backend_cleanup_unconfirmed",
    });
    await vi.advanceTimersByTimeAsync(6001);
    await closing;
    expect(client.cleanupState).toBe("unknown");
    expect(spawn).toHaveBeenCalledTimes(1);
  });
});

describe("optional trusted Codex read launch", () => {
  it.each([undefined, { hostId: "codex" as const, trustedTemp: "/app/tmp" }])(
    "maps only the explicit pair %j without another pipe",
    async (codexRead) => {
      const f = fixture();
      const client = await spawnCore(
        "/owned/backend",
        "profile",
        "test",
        1000,
        {
          ...f.native,
          ...(codexRead ? { codexRead } : {}),
        },
      );
      const args = vi.mocked(spawn).mock.calls[0]![1]!;
      expect(args.includes("--codex-read-host")).toBe(codexRead !== undefined);
      expect(args.includes("--codex-read-temp")).toBe(codexRead !== undefined);
      if (codexRead)
        expect(args.slice(-4)).toEqual([
          "--codex-read-host",
          "codex",
          "--codex-read-temp",
          "/app/tmp",
        ]);
      expect(vi.mocked(spawn).mock.calls[0]![2]).toEqual({
        env: engineEnvironment(process.env),
        stdio: ["pipe", "pipe", "pipe"],
      });
      await client.close();
    },
  );

  it.each([
    null,
    true,
    {},
    { hostId: "other", trustedTemp: "/app/tmp" },
    { hostId: "codex" },
    { hostId: "codex", trustedTemp: 7 },
    { hostId: "codex", trustedTemp: "/app/tmp", threadId: "other" },
    { hostId: "codex", trustedTemp: "/app/tmp", [Symbol("extra")]: true },
  ])(
    "refuses malformed adapter input before spawning: %j",
    async (codexRead) => {
      const f = fixture();
      await expect(
        spawnCore("/owned/backend", "profile", "test", 1000, {
          ...f.native,
          codexRead,
        } as NativeCoreLaunch),
      ).rejects.toMatchObject({ code: "invalid_codex_read_launch" });
      expect(spawn).not.toHaveBeenCalled();
    },
  );

  it.each(["selection", "hostId", "trustedTemp"])(
    "refuses %s accessors without invoking them",
    async (field) => {
      const f = fixture();
      const get = vi.fn(() => {
        throw new Error("Accessor must remain uncalled");
      });
      const codexRead = { hostId: "codex", trustedTemp: "/app/tmp" };
      const native = { ...f.native, codexRead };
      Object.defineProperty(
        field === "selection" ? native : codexRead,
        field === "selection" ? "codexRead" : field,
        { get },
      );
      await expect(
        spawnCore(
          "/owned/backend",
          "profile",
          "test",
          1000,
          native as NativeCoreLaunch,
        ),
      ).rejects.toMatchObject({ code: "invalid_codex_read_launch" });
      expect(get).not.toHaveBeenCalled();
      expect(spawn).not.toHaveBeenCalled();
    },
  );

  it("keeps Go path validation on the backend boundary", async () => {
    const f = fixture();
    const client = await spawnCore("/owned/backend", "profile", "test", 1000, {
      ...f.native,
      codexRead: { hostId: "codex", trustedTemp: "relative" },
    });
    expect(vi.mocked(spawn).mock.calls[0]![1]!.slice(-2)).toEqual([
      "--codex-read-temp",
      "relative",
    ]);
    await client.close();
  });
});

describe("retired recovery launch mode", () => {
  it.each([
    { startupMode: "recovery" },
    { startupMode: "other" },
    { startupMode: null },
    { startupMode: "fresh", previousHostDrainConfirmed: true },
    { startupMode: "fresh", previousHostDrainConfirmed: "false" },
    { startupMode: "fresh", hostLifetimeId: undefined },
    { startupMode: "fresh", childLaunchId: undefined },
  ])(
    "refuses an unsupported or contradictory startup mode before spawning: %j",
    async (override) => {
      const f = fixture();
      const native = {
        ...f.native,
        hostLifetimeId: "startup-host",
        childLaunchId: "startup-child",
        ...override,
      } as NativeCoreLaunch;
      await expect(
        spawnCore("/owned/backend", "profile", "test", 1000, native),
      ).rejects.toMatchObject({ state: "refused" });
      expect(spawn).not.toHaveBeenCalled();
    },
  );
});

describe("a start that still reads", () => {
  // A peer that keeps the handshake until told, and speaks on its diagnostics.
  function peer() {
    const child = Object.assign(new EventEmitter(), {
      pid: 123,
      exitCode: null,
      signalCode: null,
      stdin: new PassThrough(),
      stdout: new PassThrough(),
      stderr: new PassThrough(),
      kill: vi.fn(() => true),
    });
    child.stdin.once("finish", () => child.emit("close", 0, null));
    let asked: Request | undefined;
    const decoder = new Decoder();
    child.stdin.on("data", (bytes: Buffer) =>
      decoder.push(bytes, (value) => {
        asked = value as Request;
      }),
    );
    const moved = vi.fn();
    const client = new Client(
      child as unknown as ChildProcessWithoutNullStreams,
      true,
      undefined,
      undefined,
      moved,
    );
    let settled: string | undefined;
    const connect = (firstMs = 15_000) =>
      client
        .handshake(
          {
            protocolMajor: 1,
            protocolMinor: 0,
            buildId: "build",
            profileId: "profile",
          },
          firstMs,
          15_000,
        )
        .then(
          () => (settled = "connected"),
          (error: { code: string }) => (settled = error.code),
        );
    const reads = (count: number) =>
      child.stderr.emit("data", Buffer.from(`farol-reading ${count}\n`));
    const answer = () =>
      child.stdout.write(
        frame({
          jsonrpc: "2.0",
          id: asked!.id,
          result: {
            status: "ok",
            data: {
              protocolMajor: 1,
              protocolMinor: 0,
              buildId: "build",
              profileId: "profile",
              backendGeneration: "backend",
              capabilities: [],
              maxFrameBytes: 1048576,
            },
            requestId: asked!.id,
            context: { profileId: "profile", backendGeneration: "backend" },
          },
        }),
      );
    return {
      child,
      client,
      moved,
      connect,
      reads,
      answer,
      settled: () => settled,
    };
  }

  it("waits as long as the count grows and then answers", async () => {
    vi.useFakeTimers();
    const engine = peer();
    const done = engine.connect();
    for (let count = 1; count <= 10; count++) {
      await vi.advanceTimersByTimeAsync(14_000);
      engine.reads(count * 100);
    }
    expect(engine.settled()).toBeUndefined();
    expect(engine.moved).toHaveBeenCalledTimes(10);
    await vi.advanceTimersByTimeAsync(14_000);
    engine.answer();
    await done;
    expect(engine.settled()).toBe("connected");
    // Nothing the engine says later restarts or tells anything.
    engine.reads(5000);
    expect(engine.moved).toHaveBeenCalledTimes(10);
    await engine.client.close();
  });

  it.each([
    ["says nothing", () => {}, 15_000],
    [
      "repeats one count",
      (reads: (count: number) => void) => reads(7),
      // The one growth gives the time once more.
      29_000,
    ],
  ])(
    "gives up after the usual time without movement when it %s",
    async (_name, speak, total) => {
      vi.useFakeTimers();
      const engine = peer();
      const done = engine.connect();
      await vi.advanceTimersByTimeAsync(14_000);
      speak(engine.reads);
      await vi.advanceTimersByTimeAsync(total - 14_000 - 1);
      expect(engine.settled()).toBeUndefined();
      await vi.advanceTimersByTimeAsync(2);
      await done;
      expect(engine.settled()).toBe("response_timeout");
    },
  );

  it("gives up after the usual time once the count stands", async () => {
    vi.useFakeTimers();
    const engine = peer();
    const done = engine.connect();
    await vi.advanceTimersByTimeAsync(10_000);
    engine.reads(1);
    await vi.advanceTimersByTimeAsync(10_000);
    engine.reads(2);
    await vi.advanceTimersByTimeAsync(14_999);
    expect(engine.settled()).toBeUndefined();
    await vi.advanceTimersByTimeAsync(2);
    await done;
    expect(engine.settled()).toBe("response_timeout");
  });

  it("gives the whole time again after a first time cut short", async () => {
    vi.useFakeTimers();
    const engine = peer();
    const done = engine.connect(1_000);
    await vi.advanceTimersByTimeAsync(900);
    engine.reads(1);
    await vi.advanceTimersByTimeAsync(14_999);
    expect(engine.settled()).toBeUndefined();
    await vi.advanceTimersByTimeAsync(2);
    await done;
    expect(engine.settled()).toBe("response_timeout");
  });

  it("hears what waited while its first time ran out", async () => {
    vi.useFakeTimers();
    const engine = peer();
    const done = engine.connect();
    // The time ends, and the line that came meanwhile is read right after.
    vi.advanceTimersToNextTimer();
    engine.reads(1);
    await vi.advanceTimersByTimeAsync(14_000);
    expect(engine.settled()).toBeUndefined();
    engine.answer();
    await done;
    expect(engine.settled()).toBe("connected");
    await engine.client.close();
  });
});

describe("explicit fresh launch", () => {
  it("keeps the Codex-read selection without an old drain acknowledgement", async () => {
    const f = fixture();
    const client = await spawnCore("/owned/backend", "profile", "test", 1000, {
      ...f.native,
      startupMode: "fresh",
      hostLifetimeId: "fresh-host",
      childLaunchId: "fresh-child",
      codexRead: { hostId: "codex", trustedTemp: "/fixture/tmp" },
    });
    const args = vi.mocked(spawn).mock.calls[0]![1]!;
    expect(args).toContain("--codex-read-host");
    expect(
      args.slice(
        args.indexOf("--startup-mode"),
        args.indexOf("--startup-mode") + 2,
      ),
    ).toEqual(["--startup-mode", "fresh"]);
    expect(args).not.toContain("--previous-host-drain-confirmed");
    expect(spawn).toHaveBeenCalledTimes(1);
    await client.close();
  });
});

describe("a start that is given up", () => {
  function setup() {
    const f = fixture(false);
    f.handshake.mockReturnValue(new Promise(() => {}));
    const quit = new AbortController();
    const start = spawnCore("/owned/backend", "profile", "test", 30000, {
      ...f.native,
      abandon: quit.signal,
    });
    const end = (code: number | null, signal: NodeJS.Signals | null) => {
      Object.assign(f.child, { exitCode: code, signalCode: signal });
      f.child.emit("close", code, signal);
    };
    return { ...f, quit, start, end };
  }

  it.each([
    ["the signal ended it", null, "SIGTERM", true],
    ["it had left cleanly", 0, null, true],
    ["it had failed by itself", 1, null, false],
    ["it had to be killed", null, "SIGKILL", false],
  ] as const)(
    "ends the starting engine, and tells that %s",
    async (_name, code, signal, clean) => {
      const f = setup();
      const failure = f.start.catch((error: unknown) => error);
      f.quit.abort();
      await vi.waitFor(() => expect(f.child.stdin.writableEnded).toBe(true));
      expect(f.child.kill).toHaveBeenCalledWith("SIGTERM");
      f.end(code, signal);
      await expect(failure).resolves.toMatchObject({
        message: "backend_start_abandoned",
        clean,
      });
    },
  );

  it("ends an engine that still reads at once", async () => {
    vi.useFakeTimers();
    const f = fixture(false);
    f.handshake.mockRestore();
    const quit = new AbortController();
    const moved = vi.fn();
    const failure = spawnCore("/owned/backend", "profile", "test", 15_000, {
      ...f.native,
      abandon: quit.signal,
      onStartReading: moved,
    }).catch((error: unknown) => error);
    const reads = (count: number) =>
      f.child.stderr.emit("data", Buffer.from(`farol-reading ${count}\n`));
    for (const count of [1, 2]) {
      await vi.advanceTimersByTimeAsync(14_000);
      reads(count);
    }
    expect(f.child.kill).not.toHaveBeenCalled();
    quit.abort();
    await vi.advanceTimersByTimeAsync(0);
    expect(f.child.kill).toHaveBeenCalledExactlyOnceWith("SIGTERM");
    // What it still says holds nothing up.
    reads(3);
    expect(moved).toHaveBeenCalledTimes(2);
    Object.assign(f.child, { signalCode: "SIGTERM" });
    f.child.emit("close", null, "SIGTERM");
    await expect(failure).resolves.toEqual(new StartAbandoned(true));
  });

  it("ends an engine that has not taken its Shell metadata", async () => {
    const f = fixture(false);
    // A pipe nobody reads: its write never completes.
    const pipe = new Writable({ write: () => {} });
    Object.assign(f.child, {
      stdio: [f.child.stdin, f.child.stdout, f.child.stderr, pipe],
    });
    const quit = new AbortController();
    const failure = spawnCore("/owned/backend", "profile", "test", 15_000, {
      ...f.native,
      hostLifetimeId: "host-one",
      childLaunchId: "child-one",
      shellMetadata: Buffer.from("synthetic startup metadata"),
      abandon: quit.signal,
    }).catch((error: unknown) => error);
    quit.abort();
    await vi.waitFor(() => expect(f.child.stdin.writableEnded).toBe(true));
    expect(f.child.kill).toHaveBeenCalledExactlyOnceWith("SIGTERM");
    Object.assign(f.child, { signalCode: "SIGTERM" });
    f.child.emit("close", null, "SIGTERM");
    await expect(failure).resolves.toEqual(new StartAbandoned(true));
    expect(f.handshake).not.toHaveBeenCalled();
    expect(pipe.destroyed).toBe(true);
  });

  it("keeps the engine's own failure when it did not end cleanly", async () => {
    const f = fixture(false);
    const quit = new AbortController();
    const refused = new Error("engine refused");
    f.handshake.mockImplementation(() => {
      quit.abort();
      throw refused;
    });
    const start = failure(
      spawnCore("/owned/backend", "profile", "test", 1000, {
        ...f.native,
        abandon: quit.signal,
      }),
    );
    await vi.waitFor(() => expect(f.child.stdin.writableEnded).toBe(true));
    Object.assign(f.child, { exitCode: 1 });
    f.child.emit("close", 1, null);
    expect(await start).toBe(refused);
  });

  it("tells a cleanup that is not confirmed", async () => {
    vi.useFakeTimers();
    const f = setup();
    const start = failure(f.start);
    f.quit.abort();
    await vi.advanceTimersByTimeAsync(6001);
    expect(await start).toMatchObject({
      state: "unknown",
      code: "backend_cleanup_unconfirmed",
    });
  });

  it("spawns nothing once it was given up", async () => {
    const f = fixture();
    vi.mocked(spawn).mockClear();
    await expect(
      spawnCore("/owned/backend", "profile", "test", 1000, {
        ...f.native,
        abandon: AbortSignal.abort(),
      }),
    ).rejects.toMatchObject({ clean: true });
    expect(spawn).not.toHaveBeenCalled();
  });
});
