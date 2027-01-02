import { EventEmitter } from "node:events";
import { PassThrough } from "node:stream";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Client } from "./client.ts";
import { Decoder, frame } from "./channel/frame.ts";
import type { Json, Request } from "./wire.ts";

// A client over a framed in-memory peer that answers the handshake alone. It
// proves the client's rules, not what Go does.
function scripted(said: Readonly<Record<string, Json>> = {}) {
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
async function connected(...given: Parameters<typeof scripted>) {
  const f = scripted(...given);
  await f.connect();
  return f;
}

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

  it.each([
    [-32600, "private diagnostic", "refused", "handshake_refused"],
    [-32600, "SETTINGS_CORRUPT", "refused", "handshake_refused"],
    [-32001, "SETTINGS_CORRUPT", "refused", "SETTINGS_CORRUPT"],
    [-32001, "FRESH_SESSION_CLAIM_BUSY", "refused", "FRESH_SESSION_CLAIM_BUSY"],
    [-32001, "STARTUP_UNCONFIRMED", "unknown", "STARTUP_UNCONFIRMED"],
    [-32001, "PROFILE_CLEANUP_UNKNOWN", "unknown", "PROFILE_CLEANUP_UNKNOWN"],
  ] as const)(
    "closes the pipe for handshake error %s %s",
    async (number, message, state, code) => {
      const f = scripted();
      f.child.stdin.removeAllListeners("data");
      f.child.stdin.on("data", (bytes: Buffer) =>
        new Decoder().push(bytes, (value) =>
          f.child.stdout.write(
            frame({
              jsonrpc: "2.0",
              id: (value as Request).id,
              error: { code: number, message },
            }),
          ),
        ),
      );
      await expect(f.connect()).rejects.toMatchObject({
        state,
        code,
      });
      expect(f.client.lifecycleObservations).toMatchObject([
        { event: "failure", phase: "startup", code: "handshake_refused" },
      ]);
    },
  );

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
